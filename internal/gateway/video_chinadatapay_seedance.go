package gateway

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/yetone/magpie/internal/provider"
)

// ChinaDataPay Seedance video adapter, copied from magpie's Volcengine Ark
// task handling so shared core types (PresetDef, FromPreset, sameSite,
// draw_volcengine.go) stay untouched.
//
// Create: POST <origin>/api/v3/contents/generations/tasks
// Poll:   GET  <origin>/api/v3/contents/generations/tasks/{id}

var chinaDataPaySeedanceTextFields = []string{
	"model", "ratio", "resolution", "safety_identifier",
	"callback_url", "service_tier", "output_format", "omni_reference_task_type",
}

var chinaDataPaySeedanceVideoTiers = []struct {
	name   string
	pixels float64
}{
	{"480p", 864 * 496},
	{"720p", 1280 * 720},
	{"1080p", 1920 * 1080},
	{"4k", 3840 * 2160},
}

var chinaDataPaySeedanceVideoRatios = []string{"16:9", "4:3", "1:1", "3:4", "9:16", "21:9"}

func chinaDataPayIsSeedanceModel(id string) bool {
	return strings.Contains(strings.ToLower(id), "seedance")
}

func chinaDataPaySeedanceTasks(p provider.Provider) string {
	if base := p.MediaBase(); base != "" {
		return base + "/contents/generations/tasks"
	}
	return chinaDataPayOrigin(p) + "/api/v3/contents/generations/tasks"
}

func chinaDataPaySeedanceVideoSize(size string) (resolution, ratio string) {
	size = strings.ToLower(strings.TrimSpace(size))
	for _, t := range chinaDataPaySeedanceVideoTiers {
		if size == t.name || t.name == "4k" && size == "2160p" {
			return t.name, ""
		}
	}
	if strings.Contains(size, ":") {
		w, h, _ := strings.Cut(size, ":")
		return "", aspectAmong(w+"x"+h, chinaDataPaySeedanceVideoRatios)
	}
	w, h, ok := strings.Cut(size, "x")
	if !ok {
		return "", ""
	}
	x, err1 := strconv.ParseFloat(w, 64)
	y, err2 := strconv.ParseFloat(h, 64)
	if err1 != nil || err2 != nil || x <= 0 || y <= 0 {
		return "", ""
	}
	best := math.Inf(1)
	for _, t := range chinaDataPaySeedanceVideoTiers {
		if d := math.Abs(math.Log(x * y / t.pixels)); d < best {
			best, resolution = d, t.name
		}
	}
	return resolution, aspectAmong(size, chinaDataPaySeedanceVideoRatios)
}

func chinaDataPaySeedanceFormValue(k string, v any) any {
	str, ok := v.(string)
	if !ok || slices.Contains(chinaDataPaySeedanceTextFields, k) {
		return v
	}
	var typed any
	if json.Unmarshal([]byte(str), &typed) == nil {
		switch typed.(type) {
		case bool, float64, []any, map[string]any:
			return typed
		}
	}
	return v
}

func chinaDataPaySeedanceVideoBody(model string, f filming) []byte {
	req := map[string]any{}
	for k, v := range f.Extra {
		if f.Form {
			v = chinaDataPaySeedanceFormValue(k, v)
		}
		req[k] = v
	}
	content, _ := req["content"].([]any)
	content = slices.Clone(content)
	said := slices.ContainsFunc(content, func(e any) bool {
		m, _ := e.(map[string]any)
		return m["type"] == "text"
	})
	if f.Prompt != "" && !said {
		content = append([]any{map[string]any{"type": "text", "text": f.Prompt}}, content...)
	}
	frame := func(pic *picture, role string) {
		content = append(content, map[string]any{"type": "image_url", "image_url": map[string]string{"url": pic.dataURL()}, "role": role})
	}
	if f.Start != nil {
		frame(f.Start, "first_frame")
	}
	if f.End != nil {
		frame(f.End, "last_frame")
	}
	for i := range f.References {
		frame(&f.References[i], "reference_image")
	}
	req["model"], req["content"] = model, content
	set := func(k string, v any) {
		if _, named := req[k]; !named {
			req[k] = v
		}
	}
	if f.Seconds != "" {
		n, _ := strconv.Atoi(f.Seconds)
		set("duration", n)
	}
	res, ar := chinaDataPaySeedanceVideoSize(f.Size)
	if ar != "" {
		set("ratio", ar)
	}
	if res != "" {
		set("resolution", res)
	}
	b, _ := json.Marshal(req)
	return b
}

func (s *Server) chinaDataPaySeedanceVideoStatus(ctx context.Context, p provider.Provider, vendorID string) (videoState, int, error) {
	var st videoState
	at := chinaDataPaySeedanceTasks(p) + "/" + url.PathEscape(vendorID)
	b, code, err := s.sendAs(ctx, p, http.MethodGet, at, "", nil, true)
	if err != nil {
		return st, code, err
	}
	if err := json.Unmarshal(b, &st); err != nil {
		return st, 502, fmt.Errorf("%s's answer isn't a video's: %v", p.Name, err)
	}
	json.Unmarshal(b, &st.Ark)
	if st.Ark == nil {
		st.Ark = map[string]any{}
	}
	return st, code, nil
}
