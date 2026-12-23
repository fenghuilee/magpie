package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/yetone/magpie/internal/provider"
)

// ChinaDataPay Seedream image adapter, copied from draw_volcengine.go so core
// files and draw_volcengine.go stay untouched.
//
// Create: POST <origin>/api/v3/images/generations

var chinaDataPaySeedreamRatioSizes = map[string]string{
	"1:1": "2048x2048", "4:3": "2304x1728", "3:4": "1728x2304",
	"16:9": "2848x1600", "9:16": "1600x2848", "3:2": "2496x1664",
	"2:3": "1664x2496", "21:9": "3136x1344",
}

var chinaDataPaySeedreamTextFields = []string{
	"model", "prompt", "size", "sequential_image_generation", "output_format", "background", "response_format",
}

func chinaDataPayIsSeedreamModel(id string) bool {
	return strings.Contains(strings.ToLower(id), "seedream")
}

func chinaDataPaySeedreamURL(p provider.Provider) string {
	if base := p.MediaBase(); base != "" {
		return base + "/images/generations"
	}
	return chinaDataPayOrigin(p) + "/api/v3/images/generations"
}

func chinaDataPaySeedreamSize(size string) (string, error) {
	size = strings.TrimSpace(size)
	switch {
	case size == "" || strings.EqualFold(size, "auto"):
		return "", nil
	case strings.Contains(size, ":"):
		if s, ok := chinaDataPaySeedreamRatioSizes[strings.ReplaceAll(size, " ", "")]; ok {
			return s, nil
		}
		return "", fmt.Errorf("ChinaDataPay Seedream takes no aspect ratio as size, and %q isn't one magpie can turn into a size (it can: 1:1, 4:3, 3:4, 16:9, 9:16, 3:2, 2:3, 21:9): describe the ratio in the prompt and leave size out, or give WIDTHxHEIGHT (e.g. 2048x2048)", size)
	}
	return size, nil
}

func chinaDataPaySeedreamFormValue(k string, v any) any {
	str, ok := v.(string)
	if !ok || slices.Contains(chinaDataPaySeedreamTextFields, k) {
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

func chinaDataPaySeedreamBody(model string, d drawing) ([]byte, error) {
	if d.Mask != nil {
		return nil, errors.New("ChinaDataPay Seedream takes no mask: say in the prompt which part of the image to change")
	}
	if d.Markup != nil {
		return nil, errors.New("ChinaDataPay Seedream takes no markup layer: say in the prompt what to change")
	}
	size, err := seedreamSize(model, d.shape(), d.Tier)
	if d.Tier == "" {
		size, err = chinaDataPaySeedreamSize(d.Size)
	}
	if err != nil {
		return nil, err
	}
	req := map[string]any{"watermark": false}
	for k, v := range d.Extra {
		if d.Form {
			v = chinaDataPaySeedreamFormValue(k, v)
		}
		req[k] = v
	}
	if on, _ := req["stream"].(bool); on {
		return nil, errors.New("ChinaDataPay Seedream streams its images in events of its own, which /v1/images/generations doesn't give: leave stream out, or ask /v1/magpie/native/chinadatapay/api/v3/images/generations")
	}
	delete(req, "stream")
	req["model"] = model
	if d.Prompt != "" {
		req["prompt"] = d.Prompt
	}
	req["response_format"] = "b64_json"
	if strings.EqualFold(d.Want, "url") {
		req["response_format"] = "url"
	}
	if size != "" {
		req["size"] = size
	}
	switch f := strings.ToLower(d.Format); f {
	case "png", "jpeg":
		req["output_format"] = f
	case "jpg":
		req["output_format"] = "jpeg"
	}
	if strings.EqualFold(d.Background, "transparent") {
		req["background"] = "transparent"
	}
	switch len(d.Images) {
	case 0:
	case 1:
		req["image"] = d.Images[0].dataURL()
	default:
		var urls []string
		for _, pic := range d.Images {
			urls = append(urls, pic.dataURL())
		}
		req["image"] = urls
	}
	return json.Marshal(req)
}

func (s *Server) drawChinaDataPaySeedream(ctx context.Context, p provider.Provider, model string, d drawing) (drawn, int, error) {
	body, err := chinaDataPaySeedreamBody(model, d)
	if err != nil {
		return drawn{}, http.StatusBadRequest, err
	}
	body = rewriteModel(body, provider.UpstreamName(p, model))
	url := chinaDataPaySeedreamURL(p)
	return s.eachDrawing(ctx, max(d.N, 1), func(ctx context.Context) (drawn, int, error) {
		b, code, err := s.send(ctx, p, url, "application/json", body, true)
		if err != nil {
			return drawn{}, code, err
		}
		return readImagesAnswer(p, url, b, code)
	})
}
