package agent

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/Autumn-27/norma/llm"
	"github.com/golang-jwt/jwt/v5"
)

func TestVertexEndpointURL(t *testing.T) {
	cases := []struct {
		base, proj, loc, model string
		stream                 bool
		want                   string
	}{
		{
			base: "", proj: "my-proj", loc: "global", model: "gemini-2.5-pro", stream: false,
			want: "https://aiplatform.googleapis.com/v1/projects/my-proj/locations/global/publishers/google/models/gemini-2.5-pro:generateContent",
		},
		{
			base: "", proj: "my-proj", loc: "", model: "gemini-2.5-pro", stream: true,
			want: "https://aiplatform.googleapis.com/v1/projects/my-proj/locations/global/publishers/google/models/gemini-2.5-pro:streamGenerateContent?alt=sse",
		},
		{
			base: "", proj: "my-proj", loc: "us-central1", model: "models/gemini-2.5-flash", stream: false,
			want: "https://us-central1-aiplatform.googleapis.com/v1/projects/my-proj/locations/us-central1/publishers/google/models/gemini-2.5-flash:generateContent",
		},
		{
			base: "https://proxy.example/vertex/v1/projects/old/locations/global/publishers/google/models/m:generateContent",
			proj: "my-proj", loc: "europe-west1", model: "gemini-2.5-pro", stream: false,
			want: "https://proxy.example/vertex/v1/projects/my-proj/locations/europe-west1/publishers/google/models/gemini-2.5-pro:generateContent",
		},
	}
	for _, tc := range cases {
		got := VertexEndpointURL(tc.base, tc.proj, tc.loc, tc.model, tc.stream)
		if got != tc.want {
			t.Errorf("VertexEndpointURL(%q, %q, %q, %q, %v) = %q, want %q",
				tc.base, tc.proj, tc.loc, tc.model, tc.stream, got, tc.want)
		}
	}
}

func TestVertexConfigAndFromEnv(t *testing.T) {
	t.Setenv("ANTHROPIC_API_KEY", "")
	t.Setenv("OPENAI_API_KEY", "")
	t.Setenv("GEMINI_API_KEY", "")
	t.Setenv("GOOGLE_API_KEY", "")
	t.Setenv("ARTEX_LLM_PROVIDER", "vertex")
	t.Setenv("ARTEX_LLM_MODEL", "")
	t.Setenv("ARTEX_LLM_BASE_URL", "")
	t.Setenv("VERTEX_PROJECT", "proj-123")
	t.Setenv("VERTEX_LOCATION", "")
	t.Setenv("VERTEX_AUTH_MODE", "adc")
	t.Setenv("GOOGLE_APPLICATION_CREDENTIALS", "")

	c, ok := FromEnv()
	if !ok {
		t.Fatal("expected FromEnv() ok=true for vertex")
	}
	if c.Format != FormatVertex || c.Provider() != "vertex" {
		t.Fatalf("format=%v provider=%q, want vertex", c.Format, c.Provider())
	}
	if c.VertexProject != "proj-123" || c.VertexLocation != "global" || c.VertexAuthMode != "adc" {
		t.Fatalf("unexpected vertex config: %+v", c)
	}
	if !c.HasCredentials() {
		t.Fatal("expected HasCredentials()=true for adc with project")
	}

	saCfg := ConfigFrom("vertex", "gemini-2.5-pro", "", "", "")
	saCfg.VertexProject = "proj-123"
	saCfg.VertexAuthMode = "service_account"
	if saCfg.HasCredentials() {
		t.Fatal("expected HasCredentials()=false when service_account has empty APIKey")
	}
	saCfg.APIKey = "/tmp/sa.json"
	if !saCfg.HasCredentials() {
		t.Fatal("expected HasCredentials()=true when service_account has APIKey")
	}
}

func TestVertexProviderADCAuth(t *testing.T) {
	var tokenCalls atomic.Int32
	var apiCalls atomic.Int32
	var gotAuth string
	var gotPath string

	// Mock Vertex AI + OAuth2 token endpoint on the same test server.
	// Since ADC authorized_user uses defaultGoogleTokenURL, we test tokenSource
	// with a custom tokenURL AND end-to-end via GOOGLE_APPLICATION_CREDENTIALS.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/token":
			tokenCalls.Add(1)
			if err := r.ParseForm(); err != nil {
				t.Fatal(err)
			}
			if r.Form.Get("grant_type") != "refresh_token" || r.Form.Get("refresh_token") != "1//refresh-test" {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"access_token":"adc-access-tok","expires_in":3600}`))
		case "/v1/projects/my-proj/locations/global/publishers/google/models/gemini-2.5-pro:generateContent":
			apiCalls.Add(1)
			gotAuth = r.Header.Get("Authorization")
			gotPath = r.URL.Path
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"candidates":[{"content":{"role":"model","parts":[{"text":"OK"}]},"finishReason":"STOP"}]}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	dir := t.TempDir()
	adcPath := filepath.Join(dir, "application_default_credentials.json")
	adcJSON := `{"client_id":"cid","client_secret":"csec","refresh_token":"1//refresh-test","type":"authorized_user","quota_project_id":"my-proj"}`
	if err := os.WriteFile(adcPath, []byte(adcJSON), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CLOUDSDK_CONFIG", dir)
	t.Setenv("GOOGLE_APPLICATION_CREDENTIALS", "")

	cfg := ConfigFrom("vertex", "gemini-2.5-pro", srv.URL, "", "")
	cfg.VertexProject = "my-proj"
	cfg.VertexLocation = "global"
	cfg.VertexAuthMode = "adc"

	p, err := newGeminiProvider(cfg, srv.Client())
	if err != nil {
		t.Fatalf("newGeminiProvider: %v", err)
	}
	p.tokenSource.tokenURL = srv.URL + "/token"

	resp, _, _, err := p.Complete(context.Background(), llm.CompletionRequest{
		Messages: []llm.Message{{Role: llm.RoleUser, Content: []llm.ContentBlock{{Type: llm.BlockText, Text: "hi"}}}},
	})
	if err != nil {
		t.Fatalf("Complete 1: %v", err)
	}
	if len(resp.Content) == 0 || resp.Content[0].Text != "OK" {
		t.Fatalf("unexpected resp: %+v", resp)
	}
	if gotAuth != "Bearer adc-access-tok" {
		t.Fatalf("Authorization=%q, want Bearer adc-access-tok", gotAuth)
	}
	if !strings.Contains(gotPath, "/projects/my-proj/locations/global/publishers/google/models/gemini-2.5-pro:generateContent") {
		t.Fatalf("unexpected path: %s", gotPath)
	}

	// Second call should reuse cached token without hitting /token again.
	if _, _, _, err := p.Complete(context.Background(), llm.CompletionRequest{
		Messages: []llm.Message{{Role: llm.RoleUser, Content: []llm.ContentBlock{{Type: llm.BlockText, Text: "hi2"}}}},
	}); err != nil {
		t.Fatalf("Complete 2: %v", err)
	}
	if tokenCalls.Load() != 1 {
		t.Fatalf("tokenCalls=%d, want 1 (cached)", tokenCalls.Load())
	}
	if apiCalls.Load() != 2 {
		t.Fatalf("apiCalls=%d, want 2", apiCalls.Load())
	}
}

func TestVertexProviderServiceAccountAnd401Refresh(t *testing.T) {
	privKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	pkcs8, err := x509.MarshalPKCS8PrivateKey(privKey)
	if err != nil {
		t.Fatal(err)
	}
	pemBytes := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: pkcs8})

	var tokenCalls atomic.Int32
	var apiCalls atomic.Int32

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/oauth2/token":
			n := tokenCalls.Add(1)
			if err := r.ParseForm(); err != nil {
				t.Fatal(err)
			}
			if r.Form.Get("grant_type") != "urn:ietf:params:oauth:grant-type:jwt-bearer" {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			assertion := r.Form.Get("assertion")
			tok, err := jwt.Parse(assertion, func(t *jwt.Token) (any, error) {
				return &privKey.PublicKey, nil
			})
			if err != nil || !tok.Valid {
				t.Fatalf("invalid JWT assertion: %v", err)
			}
			claims := tok.Claims.(jwt.MapClaims)
			if claims["iss"] != "sa@proj.iam.gserviceaccount.com" || claims["scope"] != vertexCloudScope {
				t.Fatalf("unexpected claims: %v", claims)
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"access_token":"sa-tok-` + string(rune('0'+n)) + `","expires_in":3600}`))
		case "/v1/projects/sa-proj/locations/us-central1/publishers/google/models/gemini-2.5-pro:generateContent":
			n := apiCalls.Add(1)
			if n == 1 {
				// Simulate expired token on first attempt; provider should invalidate and refresh.
				w.WriteHeader(http.StatusUnauthorized)
				_, _ = w.Write([]byte(`{"error":"expired"}`))
				return
			}
			if r.Header.Get("Authorization") != "Bearer sa-tok-2" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"candidates":[{"content":{"role":"model","parts":[{"text":"SA_OK"}]},"finishReason":"STOP"}]}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	saObj := map[string]string{
		"type":         "service_account",
		"project_id":   "sa-proj",
		"private_key":  string(pemBytes),
		"client_email": "sa@proj.iam.gserviceaccount.com",
		"token_uri":    srv.URL + "/oauth2/token",
	}
	saRaw, _ := json.Marshal(saObj)
	saPath := filepath.Join(t.TempDir(), "service-account.json")
	if err := os.WriteFile(saPath, saRaw, 0o600); err != nil {
		t.Fatal(err)
	}

	// Project omitted in Config -> falls back to project_id from service-account.json.
	cfg := ConfigFrom("vertex", "gemini-2.5-pro", srv.URL, saPath, "")
	cfg.VertexLocation = "us-central1"
	cfg.VertexAuthMode = "service_account"

	p, err := newGeminiProvider(cfg, srv.Client())
	if err != nil {
		t.Fatalf("newGeminiProvider: %v", err)
	}

	resp, _, _, err := p.Complete(context.Background(), llm.CompletionRequest{
		Messages: []llm.Message{{Role: llm.RoleUser, Content: []llm.ContentBlock{{Type: llm.BlockText, Text: "hi"}}}},
	})
	if err != nil {
		t.Fatalf("Complete: %v", err)
	}
	if len(resp.Content) == 0 || resp.Content[0].Text != "SA_OK" {
		t.Fatalf("unexpected resp: %+v", resp)
	}
	if tokenCalls.Load() != 2 || apiCalls.Load() != 2 {
		t.Fatalf("tokenCalls=%d apiCalls=%d, want 2 and 2", tokenCalls.Load(), apiCalls.Load())
	}
}

func TestVertexThirdPartyMaaSOpenAI(t *testing.T) {
	if !isVertexGeminiModel("gemini-3.8-flash") || !isVertexGeminiModel("") {
		t.Fatal("expected gemini models to be recognized as Gemini")
	}
	if isVertexGeminiModel("deepseek-v4.1-flash-maas") {
		t.Fatal("expected deepseek-v4.1-flash-maas to route to OpenAI MaaS endpoint")
	}
	if got := normalizeVertexOpenAIModel("deepseek-v4.1-flash-maas"); got != "deepseek-ai/deepseek-v4.1-flash-maas" {
		t.Fatalf("normalizeVertexOpenAIModel = %q", got)
	}
	if got := normalizeVertexOpenAIModel("deepseek-ai/deepseek-v4.1-flash-maas"); got != "deepseek-ai/deepseek-v4.1-flash-maas" {
		t.Fatalf("normalizeVertexOpenAIModel preserved = %q", got)
	}
	if got := VertexOpenAIBaseURL("", "my-proj", "global"); got != "https://aiplatform.googleapis.com/v1/projects/my-proj/locations/global/endpoints/openapi" {
		t.Fatalf("VertexOpenAIBaseURL = %q", got)
	}

	var gotAuth, gotModel string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/oauth2/token":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"access_token":"maas-tok","expires_in":3600}`))
		case "/v1/projects/my-proj/locations/global/endpoints/openapi/chat/completions":
			gotAuth = r.Header.Get("Authorization")
			var req struct {
				Model string `json:"model"`
			}
			_ = json.NewDecoder(r.Body).Decode(&req)
			gotModel = req.Model
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"id":"1","object":"chat.completion","model":"` + req.Model + `","choices":[{"index":0,"message":{"role":"assistant","content":"MAAS_OK"},"finish_reason":"stop"}],"usage":{"prompt_tokens":5,"completion_tokens":2,"total_tokens":7}}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	adcPath := filepath.Join(t.TempDir(), "adc.json")
	if err := os.WriteFile(adcPath, []byte(`{
		"type": "authorized_user",
		"client_id": "cid",
		"client_secret": "csec",
		"refresh_token": "rtok",
		"token_uri": "`+srv.URL+`/oauth2/token"
	}`), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GOOGLE_APPLICATION_CREDENTIALS", adcPath)

	cfg := ConfigFrom("vertex", "deepseek-v4.1-flash-maas", srv.URL, "", "")
	cfg.VertexProject = "my-proj"
	cfg.VertexLocation = "global"
	cfg.VertexAuthMode = "adc"

	p, err := cfg.newProvider(srv.Client(), nil)
	if err != nil {
		t.Fatalf("newProvider: %v", err)
	}
	resp, _, _, err := p.Complete(context.Background(), llm.CompletionRequest{
		Messages: []llm.Message{{Role: llm.RoleUser, Content: []llm.ContentBlock{{Type: llm.BlockText, Text: "hi"}}}},
	})
	if err != nil {
		t.Fatalf("Complete: %v", err)
	}
	if gotAuth != "Bearer maas-tok" {
		t.Fatalf("Authorization = %q, want Bearer maas-tok", gotAuth)
	}
	if gotModel != "deepseek-ai/deepseek-v4.1-flash-maas" {
		t.Fatalf("model = %q, want deepseek-ai/deepseek-v4.1-flash-maas", gotModel)
	}
	if len(resp.Content) == 0 || resp.Content[0].Text != "MAAS_OK" {
		t.Fatalf("unexpected resp: %+v", resp)
	}
}
