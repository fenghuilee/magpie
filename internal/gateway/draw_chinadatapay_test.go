package gateway

import (
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

type chinaDataPayDrawStub struct {
	*httptest.Server
	mu     sync.Mutex
	paths  []string
	auths  []string
	bodies []string
}

func newChinaDataPayDrawStub(t *testing.T) *chinaDataPayDrawStub {
	t.Helper()
	st := &chinaDataPayDrawStub{}
	st.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		st.mu.Lock()
		st.paths = append(st.paths, r.Method+" "+r.URL.Path)
		st.auths = append(st.auths, r.Header.Get("Authorization"))
		st.bodies = append(st.bodies, string(body))
		st.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodPost && r.URL.Path == "/api/v3/images/generations" {
			if strings.Contains(string(body), `"response_format":"url"`) {
				io.WriteString(w, `{"created":1,"data":[{"url":"https://cdn.example.com/seedream.png"}]}`)
				return
			}
			io.WriteString(w, `{"created":1,"data":[{"b64_json":"`+base64.StdEncoding.EncodeToString(pngBytes)+`"}]}`)
			return
		}
		w.WriteHeader(http.StatusNotFound)
		io.WriteString(w, `{"error":{"code":"NotFound","message":"no such path"}}`)
	}))
	t.Cleanup(st.Close)
	return st
}

func TestChinaDataPaySeedreamEndToEnd(t *testing.T) {
	fresh(t)
	up := newChinaDataPayDrawStub(t)

	p, err := provider.FromPreset("chinadatapay")
	if err != nil {
		t.Fatal(err)
	}
	p.Key = "cdp-key-1"
	p.Chat = up.URL + "/v1"
	p.Models = []string{"doubao-seedream-5-0-pro-260628", "doubao-seedream-5-5-261028"}
	if err := provider.Save(p); err != nil {
		t.Fatal(err)
	}

	s := New()

	// Ratio 16:9 maps to 2848x1600, watermark defaults to false, n=2 sends 2 requests without n.
	code, ans, raw := postImages(t, s, "/v1/images/generations", "application/json",
		`{"model":"chinadatapay/doubao-seedream-5-0-pro-260628","prompt":"一只站在窗台上的喜鹊","size":"16:9","n":2}`)
	if code != 200 || len(ans.Data) != 2 {
		t.Fatalf("draw: %d %s", code, raw)
	}
	up.mu.Lock()
	if len(up.paths) != 2 {
		up.mu.Unlock()
		t.Fatalf("expected 2 requests for n=2, got %d (%v)", len(up.paths), up.paths)
	}
	for i := range 2 {
		if up.paths[i] != "POST /api/v3/images/generations" || up.auths[i] != "Bearer cdp-key-1" {
			up.mu.Unlock()
			t.Fatalf("req %d: %s auth=%q", i, up.paths[i], up.auths[i])
		}
		var sent map[string]any
		if err := json.Unmarshal([]byte(up.bodies[i]), &sent); err != nil {
			up.mu.Unlock()
			t.Fatalf("decode req %d: %v", i, err)
		}
		if sent["model"] != "doubao-seedream-5-0-pro-260628" || sent["size"] != "2848x1600" || sent["watermark"] != false {
			up.mu.Unlock()
			t.Fatalf("req %d body: %v", i, sent)
		}
		if _, has := sent["n"]; has {
			up.mu.Unlock()
			t.Fatalf("req %d should not send n: %v", i, sent)
		}
	}
	up.mu.Unlock()

	// Explicit response_format=url and watermark=true pass through verbatim.
	code, _, raw = postImages(t, s, "/v1/images/generations", "application/json",
		`{"model":"chinadatapay/doubao-seedream-5-5-261028","prompt":"山间晨雾","size":"2K","response_format":"url","watermark":true}`)
	var urlAns struct {
		Data []struct {
			URL string `json:"url"`
		} `json:"data"`
	}
	if code != 200 || json.Unmarshal([]byte(raw), &urlAns) != nil || len(urlAns.Data) != 1 || urlAns.Data[0].URL != "https://cdn.example.com/seedream.png" {
		t.Fatalf("draw url: %d %s", code, raw)
	}
	up.mu.Lock()
	last := up.bodies[len(up.bodies)-1]
	up.mu.Unlock()
	var sent map[string]any
	json.Unmarshal([]byte(last), &sent)
	if sent["response_format"] != "url" || sent["watermark"] != true || sent["size"] != "2K" {
		t.Fatalf("url req body: %v", sent)
	}

	// Stream=true is refused with a pointer to the native passthrough endpoint.
	code, _, raw = postImages(t, s, "/v1/images/generations", "application/json",
		`{"model":"chinadatapay/doubao-seedream-5-0-pro-260628","prompt":"hi","stream":true}`)
	if code != 400 || !strings.Contains(string(raw), "/v1/magpie/native/chinadatapay/api/v3/images/generations") {
		t.Fatalf("expected stream refusal, got %d %s", code, raw)
	}
}
