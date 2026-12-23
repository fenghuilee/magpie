package gateway

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/yetone/magpie/internal/catalog"
	"github.com/yetone/magpie/internal/provider"
)

// ChinaDataPay video gateway entrypoint and router.
// Each upstream protocol family lives in its own isolated file:
//   - video_chinadatapay_seedance.go  (Volcengine Ark /api/v3/contents/generations/tasks)
//   - video_chinadatapay_wan.go       (DashScope Wan 3.0 & HappyWan /api/v1/services/aigc/video-generation/video-synthesis)
//   - video_chinadatapay_minimax.go   (MiniMax-H3 /v2/video_generation)

func filmsChinaDataPay(p provider.Provider) bool {
	return !p.IsRemoteMagpie() && p.Account == nil && !p.IsPlugin() && p.Preset == "chinadatapay"
}

func chinaDataPayOrigin(p provider.Provider) string {
	if u, err := url.Parse(strings.TrimSpace(p.Base(provider.Chat))); err == nil && u.Scheme != "" && u.Host != "" {
		return u.Scheme + "://" + u.Host
	}
	return "https://tp-api.chinadatapay.com:8000"
}

func chinaDataPayVideoModel(id string) bool {
	return chinaDataPayIsSeedanceModel(id) || chinaDataPayIsWanModel(id) || chinaDataPayIsMiniMaxModel(id)
}

func chinaDataPayVideomakers(p provider.Provider) []catalog.Model {
	if !filmsChinaDataPay(p) {
		return nil
	}
	out := catalog.LiveVideomakers(p.ID)
	for i := range out {
		out[i].Provider = p.ID
	}
	ms := slices.Clone(p.Available())
	for _, id := range p.Models {
		ms = append(ms, catalog.Model{ID: id, Name: id})
	}
	for _, m := range ms {
		if chinaDataPayVideoModel(m.ID) && !slices.ContainsFunc(out, func(o catalog.Model) bool { return o.ID == m.ID }) {
			m.Provider, m.Films = p.ID, true
			out = append(out, m)
		}
	}
	return out
}

func makesChinaDataPayVideo(p provider.Provider, model string) bool {
	return filmsChinaDataPay(p) && slices.ContainsFunc(withMarkedVideos(p, chinaDataPayVideomakers(p)), func(m catalog.Model) bool {
		return m.ID == model
	})
}

func chinaDataPayCreate(p provider.Provider, model string, f filming) (at, field string, body []byte, err error) {
	if chinaDataPayIsWanModel(model) {
		body, err = chinaDataPayWanVideoBody(model, f)
		return chinaDataPayWanVideoURL(p), "id", body, err
	}
	if chinaDataPayIsMiniMaxModel(model) {
		body, err = chinaDataPayMiniMaxVideoBody(model, f)
		return chinaDataPayMiniMaxURL(p), "id", body, err
	}
	return chinaDataPaySeedanceTasks(p), "id", chinaDataPaySeedanceVideoBody(model, f), nil
}

func chinaDataPayStarted(p provider.Provider, model string, b []byte) ([]byte, error) {
	if chinaDataPayIsWanModel(model) {
		return chinaDataPayWanStarted(p, model, b)
	}
	if chinaDataPayIsMiniMaxModel(model) {
		return chinaDataPayMiniMaxStarted(p, b)
	}
	return b, nil
}

func chinaDataPayError(at string, code int, b []byte, err error) error {
	if strings.Contains(at, "/api/v1/services/aigc/video-generation/video-synthesis") {
		if said := chinaDataPayWanSaid(b); said != "" {
			return fmt.Errorf("%s: %d %s: %s", provider.HostOf(at), code, http.StatusText(code), said)
		}
	}
	if strings.Contains(at, "/v2/video_generation") {
		if said := chinaDataPayMiniMaxSaid(b); said != "" {
			return fmt.Errorf("%s: %d %s: %s", provider.HostOf(at), code, http.StatusText(code), said)
		}
	}
	return err
}

func (s *Server) chinaDataPayVideoStatus(ctx context.Context, p provider.Provider, vendorID string) (videoState, int, error) {
	if strings.HasPrefix(vendorID, chinaDataPayWanPrefix) {
		return s.chinaDataPayWanVideoStatus(ctx, p, vendorID)
	}
	if strings.HasPrefix(vendorID, chinaDataPayMiniMaxPrefix) {
		return s.chinaDataPayMiniMaxVideoStatus(ctx, p, vendorID)
	}
	return s.chinaDataPaySeedanceVideoStatus(ctx, p, vendorID)
}
