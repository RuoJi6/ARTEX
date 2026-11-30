package server

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Autumn-27/artex/db"
)

func TestVertexModelListAndConnectionEndpoints(t *testing.T) {
	privKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	pkcs8, err := x509.MarshalPKCS8PrivateKey(privKey)
	if err != nil {
		t.Fatal(err)
	}
	pemBytes := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: pkcs8})

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/token":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"access_token":"vertex-test-tok","expires_in":3600}`))
		case "/v1beta1/publishers/google/models":
			if r.Header.Get("Authorization") != "Bearer vertex-test-tok" {
				t.Errorf("missing Bearer token: %q", r.Header.Get("Authorization"))
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"publisherModels":[
				{"name":"publishers/google/models/gemini-2.5-pro"},
				{"name":"publishers/google/models/gemini-2.5-flash"}
			]}`))
		case "/v1/projects/my-proj/locations/global/publishers/google/models/gemini-2.5-pro:streamGenerateContent":
			if r.Header.Get("Authorization") != "Bearer vertex-test-tok" {
				t.Errorf("missing Bearer token: %q", r.Header.Get("Authorization"))
			}
			if r.URL.Query().Get("alt") != "sse" {
				t.Errorf("missing alt=sse query, got %q", r.URL.RawQuery)
			}
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = io.WriteString(w, "data: {\"candidates\":[{\"content\":{\"role\":\"model\",\"parts\":[{\"text\":\"OK\"}]},\"finishReason\":\"STOP\"}]}\n\n")
		default:
			t.Errorf("unexpected URL %s", r.URL.RequestURI())
			http.NotFound(w, r)
		}
	}))
	defer upstream.Close()

	saRaw, _ := json.Marshal(map[string]string{
		"type":         "service_account",
		"project_id":   "my-proj",
		"private_key":  string(pemBytes),
		"client_email": "sa@my-proj.iam.gserviceaccount.com",
		"token_uri":    upstream.URL + "/token",
	})

	s := &Server{}

	t.Run("models", func(t *testing.T) {
		payload, _ := json.Marshal(map[string]any{
			"provider":         "vertex",
			"base_url":         upstream.URL,
			"api_key":          string(saRaw),
			"vertex_project":   "my-proj",
			"vertex_location":  "global",
			"vertex_auth_mode": "service_account",
		})
		w := httptest.NewRecorder()
		s.pgListModels(w, httptest.NewRequest(http.MethodPost, "/api/llm/models", strings.NewReader(string(payload))))
		var got struct {
			OK     bool     `json:"ok"`
			Models []string `json:"models"`
			Error  string   `json:"error"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil || w.Code != 200 || !got.OK {
			t.Fatalf("code=%d body=%s err=%v", w.Code, w.Body.String(), err)
		}
		if strings.Join(got.Models, ",") != "gemini-2.5-pro,gemini-2.5-flash" {
			t.Fatalf("models=%v, want [gemini-2.5-pro gemini-2.5-flash]", got.Models)
		}
	})

	t.Run("connection", func(t *testing.T) {
		payload, _ := json.Marshal(map[string]any{
			"provider":         "vertex",
			"model":            "gemini-2.5-pro",
			"base_url":         upstream.URL,
			"api_key":          string(saRaw),
			"vertex_project":   "my-proj",
			"vertex_location":  "global",
			"vertex_auth_mode": "service_account",
		})
		w := httptest.NewRecorder()
		s.testLLM(w, httptest.NewRequest(http.MethodPost, "/api/llm/test", strings.NewReader(string(payload))))
		var got struct {
			OK    bool   `json:"ok"`
			Reply string `json:"reply"`
			Error string `json:"error"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil || w.Code != 200 || !got.OK {
			t.Fatalf("code=%d body=%s err=%v", w.Code, w.Body.String(), err)
		}
		if got.Reply != "OK" {
			t.Fatalf("reply=%q, want OK", got.Reply)
		}
	})

	t.Run("missing_project", func(t *testing.T) {
		payload, _ := json.Marshal(map[string]any{
			"provider":         "vertex",
			"model":            "gemini-2.5-pro",
			"vertex_auth_mode": "adc",
		})
		w := httptest.NewRecorder()
		s.testLLM(w, httptest.NewRequest(http.MethodPost, "/api/llm/test", strings.NewReader(string(payload))))
		var got struct {
			OK    bool   `json:"ok"`
			Error string `json:"error"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil || w.Code != 200 || got.OK {
			t.Fatalf("expected ok=false for missing project, got code=%d body=%s", w.Code, w.Body.String())
		}
	})

	t.Run("dto_fields", func(t *testing.T) {
		dto := llmProfileDTO(&db.LLMProfile{
			ID:             7,
			Name:           "vertex-adc",
			Format:         "vertex",
			Model:          "gemini-2.5-pro",
			VertexProject:  "my-proj",
			VertexLocation: "global",
			VertexAuthMode: "adc",
		})
		b, err := json.Marshal(dto)
		if err != nil {
			t.Fatal(err)
		}
		var m map[string]any
		if err := json.Unmarshal(b, &m); err != nil {
			t.Fatal(err)
		}
		if m["vertex_project"] != "my-proj" || m["vertex_location"] != "global" || m["vertex_auth_mode"] != "adc" {
			t.Fatalf("missing vertex fields in DTO JSON: %s", string(b))
		}
	})
}
