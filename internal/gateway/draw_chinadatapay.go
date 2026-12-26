package gateway

import (
	"context"

	"github.com/yetone/magpie/internal/provider"
)

// ChinaDataPay image gateway entrypoint and router.
// Each upstream protocol family lives in its own isolated file:
//   - draw_chinadatapay_seedream.go  (Volcengine Ark /api/v3/images/generations)

func drawsChinaDataPay(p provider.Provider) bool {
	return !p.IsRemoteMagpie() && p.Account == nil && !p.IsPlugin() && p.Preset == "chinadatapay"
}

func (s *Server) drawChinaDataPay(ctx context.Context, p provider.Provider, model string, d drawing) (drawn, int, error) {
	return s.drawChinaDataPaySeedream(ctx, p, model, d)
}
