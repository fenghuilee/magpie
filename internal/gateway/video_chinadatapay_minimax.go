package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/yetone/magpie/internal/provider"
)

// ChinaDataPay MiniMax-H3 video adapter, copied from video_minimax.go so core
// files and video_minimax.go stay untouched.
//
// Create: POST <origin>/v2/video_generation
// Poll:   GET  <origin>/v2/query/video_generation/{task_id}

const chinaDataPayMiniMaxPrefix = "mm_"

var chinaDataPayMiniMaxRatios = []string{"adaptive", "21:9", "16:9", "4:3", "1:1", "3:4", "9:16"}

var chinaDataPayMiniMaxTextFields = []string{"resolution", "ratio", "callback_url"}

func chinaDataPayIsMiniMaxModel(id string) bool {
	switch strings.ToLower(strings.TrimSpace(id)) {
	case "minimax-h3", "minimax-h3-sjb", "minimax.cn/minimax-h3":
		return true
	}
	return false
}

func chinaDataPayMiniMaxURL(p provider.Provider) string {
	return chinaDataPayOrigin(p) + "/v2/video_generation"
}

func chinaDataPayMiniMaxFormValue(k string, v any) any {
	str, ok := v.(string)
	if !ok || slices.Contains(chinaDataPayMiniMaxTextFields, k) {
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

func chinaDataPayMiniMaxVideoBody(model string, f filming) ([]byte, error) {
	frames := f.Start != nil || f.End != nil
	if frames && len(f.References) > 0 {
		return nil, errors.New("MiniMax-H3 makes a video from a first or last frame, or from reference images, not both: send one or the other")
	}
	if len(f.References) > 9 {
		return nil, fmt.Errorf("MiniMax-H3 takes at most 9 reference images, not %d", len(f.References))
	}

	extra := map[string]any{}
	for k, v := range f.Extra {
		if f.Form {
			v = chinaDataPayMiniMaxFormValue(k, v)
		}
		extra[k] = v
	}

	var content []any
	if existing, ok := extra["content"].([]any); ok {
		content = slices.Clone(existing)
	}
	said := slices.ContainsFunc(content, func(e any) bool {
		m, _ := e.(map[string]any)
		return m["type"] == "text"
	})
	if f.Prompt != "" && !said {
		content = append([]any{map[string]any{"type": "text", "text": f.Prompt}}, content...)
	}
	add := func(pic picture, role string) {
		content = append(content, map[string]any{"type": "image_url", "image_url": map[string]string{"url": pic.dataURL()}, "role": role})
	}
	if f.Start != nil {
		add(*f.Start, "first_frame")
	}
	if f.End != nil {
		add(*f.End, "last_frame")
	}
	for _, pic := range f.References {
		add(pic, "reference_image")
	}

	seconds := 5
	if f.Seconds != "" {
		n, err := strconv.Atoi(strings.TrimSpace(f.Seconds))
		if err != nil {
			return nil, fmt.Errorf("seconds %q isn't a whole number of seconds", f.Seconds)
		}
		seconds = n
	}
	seconds = min(max(seconds, 4), 15)

	resolution := "768P"
	if s, ok := extra["resolution"].(string); ok && strings.TrimSpace(s) != "" {
		resolution = strings.ToUpper(strings.TrimSpace(s))
	} else {
		switch pixelResolution(f.Size) {
		case "1080p":
			resolution = "2K"
		case "720p", "480p":
			resolution = "768P"
		}
	}

	req := map[string]any{
		"model":      model,
		"content":    content,
		"duration":   seconds,
		"resolution": resolution,
	}

	// Ratio: honor explicit caller ratio, else derive from size when not using frames.
	if r, ok := extra["ratio"].(string); ok && strings.TrimSpace(r) != "" {
		req["ratio"] = strings.TrimSpace(r)
	} else if !frames {
		size := strings.TrimSpace(f.Size)
		if a, b, ok := strings.Cut(size, ":"); ok {
			size = a + "x" + b
		}
		if ar := aspectAmong(size, chinaDataPayMiniMaxRatios[1:]); ar != "" {
			req["ratio"] = ar
		} else if len(f.References) == 0 {
			req["ratio"] = "16:9"
		}
	}

	// Preserve ChinaDataPay MiniMax-H3 optional fields when explicitly set
	// (especially aigc_watermark: false, which must be sent verbatim and omitted otherwise).
	if wm, ok := extra["aigc_watermark"]; ok {
		req["aigc_watermark"] = wm
	}
	if cb, ok := extra["callback_url"].(string); ok && strings.TrimSpace(cb) != "" {
		req["callback_url"] = strings.TrimSpace(cb)
	}
	return json.Marshal(req)
}

func chinaDataPayMiniMaxSaid(b []byte) string {
	var e struct {
		ErrorCode string `json:"error_code"`
		Message   string `json:"message"`
		Error     struct {
			Type    string `json:"type"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if json.Unmarshal(b, &e) != nil {
		return ""
	}
	if e.Message != "" {
		if e.ErrorCode != "" {
			return e.ErrorCode + ": " + e.Message
		}
		return e.Message
	}
	return e.Error.Message
}

func chinaDataPayMiniMaxStarted(p provider.Provider, b []byte) ([]byte, error) {
	var res struct {
		TaskID string `json:"task_id"`
	}
	if json.Unmarshal(b, &res) != nil || res.TaskID == "" {
		if said := chinaDataPayMiniMaxSaid(b); said != "" {
			return nil, errors.New(nameOnce(p, said))
		}
		return nil, fmt.Errorf("%s started no video: its answer had no task_id: %.200s", p.Name, b)
	}
	out, _ := json.Marshal(map[string]string{"id": chinaDataPayMiniMaxPrefix + res.TaskID})
	return out, nil
}

func (s *Server) chinaDataPayMiniMaxVideoStatus(ctx context.Context, p provider.Provider, vendorID string) (videoState, int, error) {
	var st videoState
	taskID, ok := strings.CutPrefix(vendorID, chinaDataPayMiniMaxPrefix)
	if !ok || taskID == "" || strings.ContainsAny(taskID, "/?#") {
		return st, 404, errors.New("this isn't the id of a MiniMax-H3 video started at ChinaDataPay")
	}
	at := chinaDataPayOrigin(p) + "/v2/query/video_generation/" + url.PathEscape(taskID)
	b, code, err := s.sendAs(ctx, p, http.MethodGet, at, "", nil, true)
	if err != nil {
		if said := chinaDataPayMiniMaxSaid(b); said != "" {
			err = fmt.Errorf("%s: %d %s: %s", provider.HostOf(at), code, http.StatusText(code), said)
		}
		return st, code, err
	}
	var res struct {
		Task struct {
			ID       string  `json:"id"`
			Model    string  `json:"model"`
			Status   string  `json:"status"`
			Duration float64 `json:"duration"`
			Content  struct {
				URL string `json:"url"`
			} `json:"content"`
			Error struct {
				Code    json.RawMessage `json:"code"`
				Message string          `json:"message"`
			} `json:"error"`
		} `json:"task"`
	}
	if err := json.Unmarshal(b, &res); err != nil || res.Task.Status == "" {
		if said := chinaDataPayMiniMaxSaid(b); said != "" {
			return st, 502, errors.New(nameOnce(p, said))
		}
		return st, 502, fmt.Errorf("%s's answer isn't a video task's: %.200s", p.Name, b)
	}
	st.Status = res.Task.Status
	st.Model = res.Task.Model
	st.Duration = res.Task.Duration
	st.Video.URL = res.Task.Content.URL
	if res.Task.Status == "failed" {
		st.Error.Code = strings.Trim(string(res.Task.Error.Code), `"`)
		st.Error.Message = res.Task.Error.Message
	}
	return st, 200, nil
}
