package gateway

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/yetone/magpie/internal/catalog"
	"github.com/yetone/magpie/internal/provider"
)

type chinaDataPayStub struct {
	*httptest.Server
	mu     sync.Mutex
	paths  []string
	bodies []string
	auths  []string
	polled int
}

func newChinaDataPayStub(t *testing.T) *chinaDataPayStub {
	t.Helper()
	st := &chinaDataPayStub{}
	st.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		st.mu.Lock()
		defer st.mu.Unlock()
		st.paths = append(st.paths, r.Method+" "+r.URL.Path)
		st.bodies = append(st.bodies, string(body))
		st.auths = append(st.auths, r.Header.Get("Authorization"))
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v1/models":
			io.WriteString(w, `{"object":"list","data":[{"id":"doubao-seedance-2.5","object":"model"},{"id":"doubao-seedance-1-5-pro-251215","object":"model"},{"id":"wan3.0-video","object":"model"},{"id":"wan3.0-video-prime","object":"model"},{"id":"happywan","object":"model"},{"id":"happywan-prime","object":"model"},{"id":"other-chat-model","object":"model"}]}`)
		case r.Method == http.MethodPost && r.URL.Path == "/api/v3/contents/generations/tasks":
			io.WriteString(w, volcengineVideoCreateResponse)
		case r.Method == http.MethodGet && r.URL.Path == "/api/v3/contents/generations/tasks/cgt-20261008165954-4sc9n":
			st.polled++
			if st.polled == 1 {
				io.WriteString(w, volcengineVideoRunningResponse)
			} else {
				io.WriteString(w, strings.Replace(volcengineVideoSucceededResponse, "VIDEO_URL", st.URL+"/cdn/video.mp4", 1))
			}
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/services/aigc/video-generation/video-synthesis":
			if strings.Contains(string(body), `"duration":999`) {
				w.WriteHeader(http.StatusBadRequest)
				io.WriteString(w, `{"code":"invalid_wan_duration","message":"wan duration must be between 2 and 30, or -1","data":null}`)
				return
			}
			io.WriteString(w, `{"request_id":"req_20260904_001","output":{"task_status":"PENDING","task_id":"task_7K4M2P9Q8R6T"}}`)
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/tasks/task_7K4M2P9Q8R6T":
			io.WriteString(w, `{"request_id":"req_20260904_002","output":{"task_id":"task_7K4M2P9Q8R6T","task_status":"SUCCEEDED","video_url":"`+st.URL+`/cdn/wan.mp4","output_format":"mp4"},"usage":{"video_count":1,"duration":10.0,"input_video_duration":4.0,"output_video_duration":6.0,"fps":24,"SR":720,"ratio":"16:9"}}`)
		case r.Method == http.MethodGet && r.URL.Path == "/cdn/wan.mp4":
			w.Header().Set("Content-Type", "video/mp4")
			io.WriteString(w, "wan-video-bytes")
		case r.Method == http.MethodPost && r.URL.Path == "/v2/video_generation":
			io.WriteString(w, `{"task_id":"task_abc123def456"}`)
		case r.Method == http.MethodGet && r.URL.Path == "/v2/query/video_generation/task_abc123def456":
			io.WriteString(w, `{"task":{"id":"task_abc123def456","model":"MiniMax-H3","status":"succeeded","task_type":"generation","modality":"video","duration":6,"resolution":"768P","ratio":"16:9","content":{"url":"`+st.URL+`/cdn/mm.mp4"}}}`)
		case r.Method == http.MethodGet && r.URL.Path == "/cdn/mm.mp4":
			w.Header().Set("Content-Type", "video/mp4")
			io.WriteString(w, "minimax-video-bytes")
		case r.Method == http.MethodGet && r.URL.Path == "/cdn/video.mp4":
			w.Header().Set("Content-Type", "video/mp4")
			io.WriteString(w, "seedance-video-bytes")
		default:
			w.WriteHeader(http.StatusNotFound)
			io.WriteString(w, `{"error":{"code":"NotFound","message":"no such path"}}`)
		}
	}))
	t.Cleanup(st.Close)
	return st
}

func (st *chinaDataPayStub) last() (path, auth, body string) {
	st.mu.Lock()
	defer st.mu.Unlock()
	i := len(st.paths) - 1
	return st.paths[i], st.auths[i], st.bodies[i]
}

func TestChinaDataPaySeedanceEndToEnd(t *testing.T) {
	fresh(t)
	up := newChinaDataPayStub(t)

	p, err := provider.FromPreset("chinadatapay")
	if err != nil {
		t.Fatal(err)
	}
	p.Key = "cdp-key-1"
	p.Chat = up.URL + "/v1"
	if err := provider.Save(p); err != nil {
		t.Fatal(err)
	}

	// Model discovery hits /v1/models; Seedance entries are exposed as video models
	// automatically via video_chinadatapay.go even without "kind": "video" or MediaURL.
	ms, err := p.Fetch(context.Background())
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	var fetched []string
	for _, m := range ms {
		fetched = append(fetched, m.ID)
	}
	p.Models = fetched
	if err := provider.Save(p); err != nil {
		t.Fatal(err)
	}
	saved, err := provider.Find("chinadatapay")
	if err != nil {
		t.Fatal(err)
	}
	vids := Videomakers(*saved)
	for _, want := range []string{"doubao-seedance-2.5", "wan3.0-video", "wan3.0-video-prime", "happywan", "happywan-prime"} {
		if !slices.ContainsFunc(vids, func(m catalog.Model) bool { return m.ID == want }) {
			t.Fatalf("Videomakers missing %q: %+v", want, vids)
		}
	}
	if slices.ContainsFunc(vids, func(m catalog.Model) bool { return m.ID == "other-chat-model" }) {
		t.Fatalf("Videomakers included chat model: %+v", vids)
	}

	s := New()

	// Create Seedance 2.5 task with Ark extension fields preserved.
	createBody := `{
		"model": "chinadatapay/doubao-seedance-2.5",
		"prompt": "一只喜鹊从枝头起飞",
		"duration": -1,
		"ratio": "adaptive",
		"resolution": "720p",
		"omni_reference_task_type": "reference",
		"output_format": "mp4",
		"generate_audio": true,
		"watermark": false
	}`
	code, obj, raw, _ := request(t, s, http.MethodPost, "/v1/videos", "application/json", createBody)
	if code != 200 || obj["status"] != "queued" || obj["model"] != "chinadatapay/doubao-seedance-2.5" {
		t.Fatalf("create: %d %s", code, raw)
	}
	id, _ := obj["id"].(string)
	if !strings.HasPrefix(id, "video_chinadatapay.cgt-20261008165954-4sc9n.") || !strings.HasSuffix(id, "."+keyMark(*saved)) {
		t.Fatalf("unexpected video id %q", id)
	}
	path, auth, body := up.last()
	if path != "POST /api/v3/contents/generations/tasks" || auth != "Bearer cdp-key-1" {
		t.Fatalf("create hit %s with auth %q", path, auth)
	}
	var sent map[string]any
	if err := json.Unmarshal([]byte(body), &sent); err != nil {
		t.Fatalf("decode sent body: %v", err)
	}
	if sent["model"] != "doubao-seedance-2.5" ||
		sent["duration"] != float64(-1) ||
		sent["ratio"] != "adaptive" ||
		sent["resolution"] != "720p" ||
		sent["omni_reference_task_type"] != "reference" ||
		sent["output_format"] != "mp4" ||
		sent["generate_audio"] != true ||
		sent["watermark"] != false {
		t.Fatalf("Seedance 2.5 fields not preserved: %v", sent)
	}

	// Add a second key; polling must stay on the key that created the task.
	saved.Keys = append(saved.Keys, provider.KeyAccount{Key: "cdp-key-2", Name: "second"})
	if err := provider.Save(*saved); err != nil {
		t.Fatal(err)
	}

	code, obj, raw, _ = request(t, s, http.MethodGet, "/v1/videos/"+id, "", "")
	if code != 200 || obj["status"] != "in_progress" {
		t.Fatalf("poll 1: %d %s", code, raw)
	}
	path, auth, _ = up.last()
	if path != "GET /api/v3/contents/generations/tasks/cgt-20261008165954-4sc9n" || auth != "Bearer cdp-key-1" {
		t.Fatalf("poll 1 hit %s with auth %q", path, auth)
	}

	code, obj, raw, _ = request(t, s, http.MethodGet, "/v1/videos/"+id, "", "")
	if code != 200 || obj["status"] != "completed" {
		t.Fatalf("poll 2: %d %s", code, raw)
	}

	// Download streams the bytes from Ark's content.video_url.
	code, _, raw, _ = request(t, s, http.MethodGet, "/v1/videos/"+id+"/content", "", "")
	if code != 200 || string(raw) != "seedance-video-bytes" {
		t.Fatalf("content: %d %q", code, raw)
	}

	// Native full-path passthrough still routes directly to /api/v3/contents/generations/tasks.
	code, obj, raw, _ = request(t, s, http.MethodPost, "/v1/magpie/native/chinadatapay/api/v3/contents/generations/tasks", "application/json",
		`{"model":"doubao-seedance-2.5","content":[{"type":"text","text":"hi"}]}`)
	if code != 200 || obj["id"] != "cgt-20261008165954-4sc9n" {
		t.Fatalf("native create: %d %s", code, raw)
	}
	path, _, _ = up.last()
	if path != "POST /api/v3/contents/generations/tasks" {
		t.Fatalf("native create hit %s", path)
	}
}

func TestChinaDataPayWanAndHappyWanEndToEnd(t *testing.T) {
	fresh(t)
	up := newChinaDataPayStub(t)

	p, err := provider.FromPreset("chinadatapay")
	if err != nil {
		t.Fatal(err)
	}
	p.Key = "cdp-key-1"
	p.Chat = up.URL + "/v1"
	p.Models = []string{"wan3.0-video", "wan3.0-video-prime", "happywan", "happywan-prime"}
	if err := provider.Save(p); err != nil {
		t.Fatal(err)
	}

	s := New()

	// HappyWan with reference_task_type, return_last_frame, output_format, and input.media.
	happyBody := `{
		"model": "chinadatapay/happywan-prime",
		"prompt": "保留图1中茶壶的颜色和造型，参照视频1的镜头运动",
		"input": {
			"media": [
				{"type": "reference_image", "url": "https://example.com/teapot.jpg"},
				{"type": "reference_video", "url": "https://example.com/cam.mp4"}
			]
		},
		"parameters": {
			"reference_task_type": "reference",
			"resolution": "720p",
			"duration": 6,
			"return_last_frame": true,
			"output_format": "mov"
		}
	}`
	code, obj, raw, _ := request(t, s, http.MethodPost, "/v1/videos", "application/json", happyBody)
	if code != 200 || obj["status"] != "queued" || obj["model"] != "chinadatapay/happywan-prime" {
		t.Fatalf("happywan create: %d %s", code, raw)
	}
	id, _ := obj["id"].(string)
	if !strings.HasPrefix(id, "video_chinadatapay.wan_") {
		t.Fatalf("expected wan_ prefix in video id, got %q", id)
	}
	path, auth, body := up.last()
	if path != "POST /api/v1/services/aigc/video-generation/video-synthesis" || auth != "Bearer cdp-key-1" {
		t.Fatalf("happywan hit %s with auth %q", path, auth)
	}
	var sent map[string]any
	if err := json.Unmarshal([]byte(body), &sent); err != nil {
		t.Fatalf("decode sent body: %v", err)
	}
	params, _ := sent["parameters"].(map[string]any)
	input, _ := sent["input"].(map[string]any)
	media, _ := input["media"].([]any)
	if sent["model"] != "happywan-prime" ||
		len(media) != 2 ||
		params["reference_task_type"] != "reference" ||
		params["resolution"] != "720P" ||
		params["duration"] != float64(6) ||
		params["return_last_frame"] != true ||
		params["output_format"] != "mov" ||
		params["watermark"] != false {
		t.Fatalf("unexpected happywan body: %v", sent)
	}

	// Poll routes via wan_ prefix to /api/v1/tasks/{task_id} and reports output_video_duration (6, not 10).
	code, obj, raw, _ = request(t, s, http.MethodGet, "/v1/videos/"+id, "", "")
	if code != 200 || obj["status"] != "completed" || obj["model"] != "chinadatapay/happywan-prime" {
		t.Fatalf("wan poll: %d %s", code, raw)
	}
	if obj["seconds"] != "6" {
		t.Fatalf("expected output_video_duration 6, got %v (full: %s)", obj["seconds"], raw)
	}
	path, auth, _ = up.last()
	if path != "GET /api/v1/tasks/task_7K4M2P9Q8R6T" || auth != "Bearer cdp-key-1" {
		t.Fatalf("wan poll hit %s with auth %q", path, auth)
	}

	// Download streams video bytes.
	code, _, raw, _ = request(t, s, http.MethodGet, "/v1/videos/"+id+"/content", "", "")
	if code != 200 || string(raw) != "wan-video-bytes" {
		t.Fatalf("wan content: %d %q", code, raw)
	}

	// Wan 3.0 duration: -1 and ratio: adaptive via flat OpenAI-style request.
	code, obj, raw, _ = request(t, s, http.MethodPost, "/v1/videos", "application/json",
		`{"model":"chinadatapay/wan3.0-video-prime","prompt":"一只小猫","seconds":"-1","parameters":{"ratio":"adaptive","resolution":"480p"}}`)
	if code != 200 || obj["status"] != "queued" {
		t.Fatalf("wan3.0 create: %d %s", code, raw)
	}
	_, _, body = up.last()
	sent = nil
	json.Unmarshal([]byte(body), &sent)
	params, _ = sent["parameters"].(map[string]any)
	if sent["model"] != "wan3.0-video-prime" || params["duration"] != float64(-1) || params["ratio"] != "adaptive" || params["resolution"] != "480P" {
		t.Fatalf("unexpected wan3.0 body: %v", sent)
	}

	// Gateway error surfaces code and message.
	code, _, raw, _ = request(t, s, http.MethodPost, "/v1/videos", "application/json",
		`{"model":"chinadatapay/wan3.0-video","prompt":"bad","seconds":"999"}`)
	if code != 400 || !strings.Contains(string(raw), "invalid_wan_duration") {
		t.Fatalf("expected invalid_wan_duration error, got %d %s", code, raw)
	}
}

func TestChinaDataPayMiniMaxH3EndToEnd(t *testing.T) {
	fresh(t)
	up := newChinaDataPayStub(t)

	p, err := provider.FromPreset("chinadatapay")
	if err != nil {
		t.Fatal(err)
	}
	p.Key = "cdp-key-1"
	p.Chat = up.URL + "/v1"
	p.Models = []string{"MiniMax-H3", "MiniMax-H3-SJB", "minimax.cn/minimax-h3", "other-chat-model"}
	if err := provider.Save(p); err != nil {
		t.Fatal(err)
	}

	vids := Videomakers(p)
	for _, want := range []string{"MiniMax-H3", "MiniMax-H3-SJB", "minimax.cn/minimax-h3"} {
		if !slices.ContainsFunc(vids, func(m catalog.Model) bool { return m.ID == want }) {
			t.Fatalf("Videomakers missing %q: %+v", want, vids)
		}
	}
	if slices.ContainsFunc(vids, func(m catalog.Model) bool { return m.ID == "other-chat-model" }) {
		t.Fatalf("Videomakers included chat model: %+v", vids)
	}

	s := New()

	// Create with explicit aigc_watermark: false (must be sent verbatim).
	code, obj, raw, _ := request(t, s, http.MethodPost, "/v1/videos", "application/json",
		`{"model":"chinadatapay/MiniMax-H3","prompt":"一只橘猫在窗台上晒太阳","seconds":"6","size":"1280x720","aigc_watermark":false}`)
	if code != 200 || obj["status"] != "queued" || obj["model"] != "chinadatapay/MiniMax-H3" {
		t.Fatalf("minimax create: %d %s", code, raw)
	}
	id, _ := obj["id"].(string)
	if !strings.HasPrefix(id, "video_chinadatapay.mm_task_abc123def456.") {
		t.Fatalf("expected mm_ prefix in video id, got %q", id)
	}
	path, auth, body := up.last()
	if path != "POST /v2/video_generation" || auth != "Bearer cdp-key-1" {
		t.Fatalf("minimax hit %s with auth %q", path, auth)
	}
	var sent map[string]any
	if err := json.Unmarshal([]byte(body), &sent); err != nil {
		t.Fatalf("decode sent body: %v", err)
	}
	if sent["model"] != "MiniMax-H3" || sent["duration"] != float64(6) || sent["resolution"] != "768P" || sent["ratio"] != "16:9" || sent["aigc_watermark"] != false {
		t.Fatalf("unexpected minimax body: %v", sent)
	}

	// Poll routes via mm_ prefix to /v2/query/video_generation/{task_id}.
	code, obj, raw, _ = request(t, s, http.MethodGet, "/v1/videos/"+id, "", "")
	if code != 200 || obj["status"] != "completed" || obj["seconds"] != "6" {
		t.Fatalf("minimax poll: %d %s", code, raw)
	}
	path, auth, _ = up.last()
	if path != "GET /v2/query/video_generation/task_abc123def456" || auth != "Bearer cdp-key-1" {
		t.Fatalf("minimax poll hit %s with auth %q", path, auth)
	}

	// Download streams video bytes.
	code, _, raw, _ = request(t, s, http.MethodGet, "/v1/videos/"+id+"/content", "", "")
	if code != 200 || string(raw) != "minimax-video-bytes" {
		t.Fatalf("minimax content: %d %q", code, raw)
	}

	// When aigc_watermark is not passed, omit it.
	code, _, raw, _ = request(t, s, http.MethodPost, "/v1/videos", "application/json",
		`{"model":"chinadatapay/minimax.cn/minimax-h3","prompt":"海边日落","seconds":"5","resolution":"2k"}`)
	if code != 200 {
		t.Fatalf("minimax alias create: %d %s", code, raw)
	}
	_, _, body = up.last()
	sent = nil
	json.Unmarshal([]byte(body), &sent)
	if _, has := sent["aigc_watermark"]; has {
		t.Fatalf("aigc_watermark should be omitted when unset: %v", sent)
	}
	if sent["model"] != "minimax.cn/minimax-h3" || sent["resolution"] != "2K" {
		t.Fatalf("unexpected alias body: %v", sent)
	}
}
