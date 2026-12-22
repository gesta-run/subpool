package store

import (
	"context"
	"testing"

	"github.com/gesta-run/subpool/internal/domain"
)

// assertDefaultModelResolution covers the SQL precedence of a key's override
// over the global default, using a key the caller already bound.
func assertDefaultModelResolution(t *testing.T, database *Postgres, key domain.APIKey) {
	t.Helper()
	ctx := context.Background()
	global := domain.DefaultModel{Model: "gpt-example", ReasoningEffort: "high"}
	override := domain.DefaultModel{Model: "gpt-example", ReasoningEffort: "low"}
	if err := database.SetDefaultModel(ctx, global); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct{ override, want domain.DefaultModel }{
		{domain.DefaultModel{}, global}, {override, override}, {domain.DefaultModel{}, global},
	} {
		if err := database.SetAPIKeyDefaultModel(ctx, key.ID, test.override); err != nil {
			t.Fatal(err)
		}
		route, err := database.ResolveAPIKey(ctx, key.KeyHMAC)
		if err != nil || route.DefaultModel != test.want {
			t.Fatalf("effective default = %+v, %v; want %+v", route.DefaultModel, err, test.want)
		}
	}
	if err := database.SetDefaultModel(ctx, domain.DefaultModel{Model: "gpt-example"}); err == nil {
		t.Fatal("database accepted a model without an effort")
	}
	settings, err := database.GetSettings(ctx)
	if err != nil || settings.DefaultModel != global {
		t.Fatalf("settings = %+v, %v", settings, err)
	}
}
