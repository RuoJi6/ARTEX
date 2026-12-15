package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/Autumn-27/artex/internal/sandbox"
	"github.com/Autumn-27/norma/llm"
	actool "github.com/Autumn-27/norma/tool"
)

// wrapSandboxFileTools confines norma's built-in filesystem tools (Read, Write,
// Edit, MultiEdit, LS, Glob, Grep) to hostRoot and translates paths between
// the container view (/workspace/...) and the host directory, enforcing symlink
// escape protection on every call.
func wrapSandboxFileTools(tools []actool.CoreTool, hostRoot, defaultSubdir string) []actool.CoreTool {
	return wrapConfinedFileTools(tools, hostRoot, defaultSubdir, true)
}

// wrapLocalFileTools confines built-in filesystem tools to hostRoot in local
// mode (without rewriting output paths to /workspace) so Task A cannot read
// Task B's files or host /tmp.
func wrapLocalFileTools(tools []actool.CoreTool, hostRoot, defaultSubdir string) []actool.CoreTool {
	return wrapConfinedFileTools(tools, hostRoot, defaultSubdir, false)
}

func wrapConfinedFileTools(tools []actool.CoreTool, hostRoot, defaultSubdir string, rewriteToContainer bool) []actool.CoreTool {
	out := make([]actool.CoreTool, len(tools))
	for i, t := range tools {
		switch t.Name() {
		case "Read", "Write", "Edit", "MultiEdit", "LS", "Glob", "Grep":
			out[i] = &sandboxFileTool{
				CoreTool:           t,
				hostRoot:           filepath.Clean(hostRoot),
				defaultSubdir:      defaultSubdir,
				rewriteToContainer: rewriteToContainer,
			}
		default:
			out[i] = t
		}
	}
	return out
}

type sandboxFileTool struct {
	actool.CoreTool
	hostRoot           string
	defaultSubdir      string
	rewriteToContainer bool
}

func (s *sandboxFileTool) Call(ctx context.Context, in json.RawMessage, tc *actool.ToolContext) (actool.Result, error) {
	rewritten, err := s.rewriteInput(in)
	if err != nil {
		return actool.Errorf("Error: " + err.Error()), nil
	}
	// Adjust ToolContext.WorkingDir to the confined default directory on host so
	// relative operations (LS/Glob/Grep without explicit path) never escape hostRoot.
	subTC := tc
	if tc != nil {
		cp := *tc
		if s.defaultSubdir != "" {
			cp.WorkingDir = filepath.Join(s.hostRoot, s.defaultSubdir)
		} else {
			cp.WorkingDir = s.hostRoot
		}
		subTC = &cp
	}
	// Never hand the host path to norma's os.*-based tools: run the operation
	// through an os.Root on the workspace so a sandbox-planted (or raced-in)
	// symlink can't redirect the control plane outside it.
	cfs, oerr := openConfinedFS(s.hostRoot)
	if oerr != nil {
		return actool.Errorf("Error: workspace unavailable: " + oerr.Error()), nil
	}
	defer cfs.Close()
	res, err := cfs.call(s.Name(), rewritten, subTC)
	if err != nil {
		return res, err
	}
	if !s.rewriteToContainer {
		return res, nil
	}
	return s.rewriteResult(res), nil
}

func (s *sandboxFileTool) rewriteInput(in json.RawMessage) (json.RawMessage, error) {
	var m map[string]any
	if err := json.Unmarshal(in, &m); err != nil {
		return in, nil
	}
	changed := false
	for _, key := range []string{"file_path", "path"} {
		rawVal, exists := m[key]
		if !exists {
			continue
		}
		strVal, ok := rawVal.(string)
		if !ok {
			continue
		}
		if strings.TrimSpace(strVal) == "" && (s.Name() == "LS" || s.Name() == "Glob" || s.Name() == "Grep") {
			if s.defaultSubdir != "" {
				m[key] = filepath.Join(s.hostRoot, s.defaultSubdir)
			} else {
				m[key] = s.hostRoot
			}
			changed = true
			continue
		}
		resolved, allowed := sandbox.ResolveConfined(s.hostRoot, s.defaultSubdir, strVal)
		if !allowed {
			if s.rewriteToContainer {
				return nil, fmt.Errorf("path %q is outside sandbox workspace (%s)", strVal, sandbox.ContainerWorkDir)
			}
			return nil, fmt.Errorf("path %q is outside task workspace (%s)", strVal, s.hostRoot)
		}
		m[key] = resolved
		changed = true
	}
	// If LS/Glob/Grep omitted path entirely, anchor it inside the sandbox root.
	if !changed && (s.Name() == "LS" || s.Name() == "Glob" || s.Name() == "Grep") {
		if _, hasPath := m["path"]; !hasPath {
			if s.defaultSubdir != "" {
				m["path"] = filepath.Join(s.hostRoot, s.defaultSubdir)
			} else {
				m["path"] = s.hostRoot
			}
			changed = true
		}
	}
	if !changed {
		return in, nil
	}
	b, err := json.Marshal(m)
	if err != nil {
		return in, err
	}
	return b, nil
}

func (s *sandboxFileTool) rewriteResult(res actool.Result) actool.Result {
	rootReal, err := filepath.EvalSymlinks(s.hostRoot)
	if err != nil {
		rootReal = s.hostRoot
	}
	for i := range res.Content {
		if res.Content[i].Type == llm.BlockText && res.Content[i].Text != "" {
			txt := res.Content[i].Text
			txt = strings.ReplaceAll(txt, rootReal, sandbox.ContainerWorkDir)
			if s.hostRoot != rootReal {
				txt = strings.ReplaceAll(txt, s.hostRoot, sandbox.ContainerWorkDir)
			}
			res.Content[i].Text = txt
		}
	}
	return res
}

// sandboxDisallowedTools lists SDK-injected tools that execute in the ARTEX
// control-plane process instead of the per-task sandbox container. With Docker
// sandboxing on they would hand the agent a shell next to jwt.key, the PG DSN
// and the docker-proxy token, so they are denied by policy (the deny stage runs
// before bypass mode). Monitor is added by agentcore itself after ToolResolve,
// so it can only be blocked here; shell_* are listed as defense in depth.
func sandboxDisallowedTools() []string {
	if !sandbox.Default().Enabled() {
		return nil
	}
	return []string{"Monitor", "shell_open", "shell_send", "shell_read", "shell_close", "shell_list"}
}
