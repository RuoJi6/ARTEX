package agent

import _ "embed"

// 提示词正文（段 [A]）不再写成 Go 字符串字面量，而是从 agent/prompts/*.default.txt 读：
//
//  1. 正文里有反引号、双引号、{{.Var}} —— 写成字面量既难读、又容易转义出错；
//  2. **同一个 .txt 既是代码默认值、又是推库（tools/prompts_snapshot.ps1 -Restore）的源**，
//     代码与 DB 不可能再各说各话（阶段 B 的「已知漂移」就是这么来的：DB 打了补丁、
//     代码默认值还是旧的，`/prompt/reset` 一按就把补丁丢了）；
//  3. 改提示词 = 改一个 .txt，diff 一眼看清。
//
// 一致性由 prompt_defaults_test.go 的漂移检查守着：代码默认值必须等于 DB 当前正文。
//
//go:embed prompts/planner.default.txt
var plannerDefaultRaw string

//go:embed prompts/worker.default.txt
var workerDefaultRaw string

// plannerDefaultTmpl is the built-in EDITABLE body (段 [A]) of the planner prompt,
// seeded into agent_prompts. Goal is a {{.Goal}} template var; the 中间产物输出规约
// tail is code-owned (artifactSpec) and appended by plannerSystem after rendering.
// 正文见 agent/prompts/planner.default.txt。
var plannerDefaultTmpl = plannerDefaultRaw

// workerDefaultTmpl is the built-in EDITABLE body (段 [A]) of the worker system
// prompt, seeded into agent_prompts. The trafficTool block and the 中间产物输出规约
// are NOT here — they are code-owned and appended by workerSystem after rendering
// (段 [B]/[C]), so editing the DB body can never drop them.
// 正文见 agent/prompts/worker.default.txt。
var workerDefaultTmpl = workerDefaultRaw
