package provider

import (
	"context"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
)

func TestChinaDataPayPreset(t *testing.T) {
	pr := Preset("chinadatapay")
	if pr == nil {
		t.Fatal("no chinadatapay preset")
	}
	if pr.Kind != KindRelay || pr.NoKey || pr.Sponsored {
		t.Errorf("kind %s, noKey %v, sponsored %v: want a relay taking a key", pr.Kind, pr.NoKey, pr.Sponsored)
	}
	if pr.Chat != "https://tp-api.chinadatapay.com:8000/v1" {
		t.Errorf("chat %q", pr.Chat)
	}
	p, err := FromPreset("chinadatapay")
	if err != nil {
		t.Fatal(err)
	}
	if p.Chat != pr.Chat {
		t.Errorf("FromPreset chat=%q, want %q", p.Chat, pr.Chat)
	}
	if got := p.BillingKind(); got != BillingPAYG {
		t.Errorf("billing %q, want %q", got, BillingPAYG)
	}
}

func TestChinaDataPayListsModelsAtV1(t *testing.T) {
	isolate(t)
	var gotPath, gotAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath, gotAuth = r.URL.Path, r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"object":"list","data":[{"id":"doubao-seedance-2.5","object":"model"},{"id":"doubao-seedance-1-5-pro-251215","object":"model"}]}`))
	}))
	t.Cleanup(srv.Close)

	p, err := FromPreset("chinadatapay")
	if err != nil {
		t.Fatal(err)
	}
	p.Key = "cdp-test-token"
	p.Chat = srv.URL + "/v1"
	p.MediaURL = srv.URL + "/api/v3"

	ms, err := p.Fetch(context.Background())
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	if gotPath != "/v1/models" || gotAuth != "Bearer cdp-test-token" {
		t.Fatalf("asked %s with auth %q, want /v1/models with Bearer cdp-test-token", gotPath, gotAuth)
	}
	var ids []string
	for _, m := range ms {
		ids = append(ids, m.ID)
	}
	if !slices.Contains(ids, "doubao-seedance-2.5") || !slices.Contains(ids, "doubao-seedance-1-5-pro-251215") {
		t.Fatalf("models %v missing Seedance ids", ids)
	}
}
