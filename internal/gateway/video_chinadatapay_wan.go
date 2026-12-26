package gateway

import (
	"context"
	"encoding/base64"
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

// ChinaDataPay Wan 3.0 / HappyWan video adapter, copied from
// video_dashscope.go so core files and video_dashscope.go stay untouched.
//
// Create: POST <origin>/api/v1/services/aigc/video-generation/video-synthesis
// Poll:   GET  <origin>/api/v1/tasks/{task_id}

const chinaDataPayWanPrefix = "wan_"

var chinaDataPayWanRatios = []string{"21:9", "16:9", "4:3", "1:1", "3:4", "9:16"}

var chinaDataPayWanInputFields = []string{"negative_prompt"}

var chinaDataPayWanTextFields = []string{
	"resolution", "ratio", "negative_prompt", "reference_task_type", "output_format",
}

func chinaDataPayIsWanModel(id string) bool {
	switch strings.ToLower(strings.TrimSpace(id)) {
	case "wan3.0-video", "wan3.0-video-prime", "happywan", "happywan-prime":
		return true
	}
	return false
}

func chinaDataPayWanVideoURL(p provider.Provider) string {
	return chinaDataPayOrigin(p) + "/api/v1/services/aigc/video-generation/video-synthesis"
}

func chinaDataPayWanFormValue(k string, v any) any {
	str, ok := v.(string)
	if !ok || slices.Contains(chinaDataPayWanTextFields, k) {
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

func chinaDataPayWanVideoBody(model string, f filming) ([]byte, error) {
	if len(f.References) > 10 && !strings.HasPrefix(strings.ToLower(model), "happywan") {
		return nil, fmt.Errorf("Wan 3.0 takes at most 10 reference images, not %d", len(f.References))
	}
	input := map[string]any{}
	params := map[string]any{}
	for k, v := range f.Extra {
		if f.Form {
			v = chinaDataPayWanFormValue(k, v)
		}
		switch k {
		case "input":
			if m, ok := v.(map[string]any); ok {
				for ik, iv := range m {
					input[ik] = iv
				}
			}
		case "parameters":
			if m, ok := v.(map[string]any); ok {
				for pk, pv := range m {
					params[pk] = pv
				}
			}
		default:
			if slices.Contains(chinaDataPayWanInputFields, k) {
				input[k] = v
			} else {
				params[k] = v
			}
		}
	}
	if f.Prompt != "" {
		if _, has := input["prompt"]; !has {
			input["prompt"] = f.Prompt
		}
	}
	var media []any
	if existing, ok := input["media"].([]any); ok {
		media = slices.Clone(existing)
	}
	add := func(pic picture, kind string) {
		media = append(media, map[string]string{"type": kind, "url": pic.dataURL()})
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
	if len(media) > 0 {
		input["media"] = media
	}
	if _, ok := params["resolution"]; !ok {
		if r := pixelResolution(f.Size); r != "" {
			params["resolution"] = strings.ToUpper(r)
		}
	} else if s, ok := params["resolution"].(string); ok {
		params["resolution"] = strings.ToUpper(strings.TrimSpace(s))
	}
	if _, ok := params["ratio"]; !ok {
		size := strings.TrimSpace(f.Size)
		if a, b, ok := strings.Cut(size, ":"); ok {
			size = a + "x" + b
		}
		if r := aspectAmong(size, chinaDataPayWanRatios); r != "" {
			params["ratio"] = r
		}
	}
	if f.Seconds != "" {
		n, err := strconv.Atoi(strings.TrimSpace(f.Seconds))
		if err != nil {
			return nil, fmt.Errorf("seconds %q isn't a whole number of seconds", f.Seconds)
		}
		if _, named := params["duration"]; !named {
			params["duration"] = n
		}
	}
	if _, ok := params["watermark"]; !ok {
		params["watermark"] = false
	}
	return json.Marshal(map[string]any{"model": model, "input": input, "parameters": params})
}

func chinaDataPayWanSaid(b []byte) string {
	var e struct {
		Code    string `json:"code"`
		Message string `json:"message"`
		Error   struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if json.Unmarshal(b, &e) != nil {
		return ""
	}
	if e.Message != "" {
		if e.Code != "" {
			return e.Code + ": " + e.Message
		}
		return e.Message
	}
	return e.Error.Message
}

func chinaDataPayWanStarted(p provider.Provider, model string, b []byte) ([]byte, error) {
	var res struct {
		Output struct {
			TaskID string `json:"task_id"`
		} `json:"output"`
	}
	if json.Unmarshal(b, &res) != nil || res.Output.TaskID == "" {
		if said := chinaDataPayWanSaid(b); said != "" {
			return nil, errors.New(nameOnce(p, said))
		}
		return nil, fmt.Errorf("%s started no video: its answer had no output.task_id: %.200s", p.Name, b)
	}
	id := chinaDataPayWanPrefix + base64.RawURLEncoding.EncodeToString([]byte(model+" "+res.Output.TaskID))
	out, _ := json.Marshal(map[string]string{"id": id})
	return out, nil
}

func chinaDataPayWanTask(vendorID string) (model, task string, ok bool) {
	raw, has := strings.CutPrefix(vendorID, chinaDataPayWanPrefix)
	if !has {
		return "", "", false
	}
	b, err := base64.RawURLEncoding.DecodeString(raw)
	if err != nil {
		return "", "", false
	}
	model, task, ok = strings.Cut(string(b), " ")
	return model, task, ok && task != "" && !strings.ContainsAny(task, "/?#")
}

func (s *Server) chinaDataPayWanVideoStatus(ctx context.Context, p provider.Provider, vendorID string) (videoState, int, error) {
	var st videoState
	model, task, ok := chinaDataPayWanTask(vendorID)
	if !ok {
		return st, 404, errors.New("this isn't the id of a Wan/HappyWan video started at ChinaDataPay")
	}
	at := chinaDataPayOrigin(p) + "/api/v1/tasks/" + url.PathEscape(task)
	b, code, err := s.sendAs(ctx, p, http.MethodGet, at, "", nil, true)
	if err != nil {
		if said := chinaDataPayWanSaid(b); said != "" {
			err = fmt.Errorf("%s: %d %s: %s", provider.HostOf(at), code, http.StatusText(code), said)
		}
		return st, code, err
	}
	var res struct {
		Output struct {
			Status       string `json:"task_status"`
			VideoURL     string `json:"video_url"`
			LastFrameURL string `json:"last_frame_url"`
			OutputFormat string `json:"output_format"`
			Code         string `json:"code"`
			Message      string `json:"message"`
		} `json:"output"`
		Usage struct {
			Duration            float64 `json:"duration"`
			OutputVideoDuration float64 `json:"output_video_duration"`
			OutputFormat        string  `json:"output_format"`
		} `json:"usage"`
	}
	if err := json.Unmarshal(b, &res); err != nil || res.Output.Status == "" {
		if said := chinaDataPayWanSaid(b); said != "" {
			return st, 502, errors.New(nameOnce(p, said))
		}
		return st, 502, fmt.Errorf("%s's answer isn't a video task's: %.200s", p.Name, b)
	}
	st.Model = model
	if res.Usage.OutputVideoDuration > 0 {
		st.Duration = res.Usage.OutputVideoDuration
	} else {
		st.Duration = res.Usage.Duration
	}
	switch res.Output.Status {
	case "SUCCEEDED":
		st.Status, st.Video.URL = "succeeded", res.Output.VideoURL
	case "RUNNING":
		st.Status = "running"
	case "FAILED":
		st.Status = "failed"
		st.Error.Code, st.Error.Message = res.Output.Code, res.Output.Message
	case "UNKNOWN":
		st.Status = "failed"
		st.Error.Code, st.Error.Message = res.Output.Code, res.Output.Message
		if st.Error.Message == "" {
			st.Status, st.Error.Code = "expired", "expired"
		}
	case "CANCELED":
		st.Status = "cancelled"
	default: // PENDING
		st.Status = "queued"
	}
	return st, 200, nil
}
