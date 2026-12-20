package secrets

import (
	"context"
	"errors"
	"testing"
)

func TestDeliveryFetchesOnlyWhatIsChosenAndEntitled(t *testing.T) {
	c, _ := catalogDB(t)
	ctx := context.Background()
	for _, e := range []struct{ id, vault, env string }{
		{"market-data", "market-data-api-key", "MARKET_DATA_KEY"}, {"market-news", "market-news-key", "MARKET_NEWS_KEY"},
		{"trades-prod", "trades-prod-password", "TRADES_PASSWORD"}, {"gone", "not-in-vault", "GONE_KEY"},
	} {
		if _, err := c.Create(ctx, e.id, Draft{Name: e.id, VaultName: e.vault, EnvVar: e.env}); err != nil {
			t.Fatal(err)
		}
	}
	d := &Delivery{Catalog: c, Vault: Fake{"market-data-api-key": "md", "market-news-key": "mn", "trades-prod-password": "tp"}}
	got, err := d.Fetch(ctx, []string{"market-*", "trades-prod", "gone", "[bad"}, []string{"market-data", "gone"})
	if err != nil {
		t.Fatal(err)
	}
	results := map[string]string{}
	for _, f := range got {
		results[f.Secret.ID] = f.Value
		if f.Err != nil {
			results[f.Secret.ID] = "error: " + f.Err.Error()
		}
	}
	if len(results) != 2 || results["market-data"] != "md" || results["gone"] != "error: "+ErrNoSecret.Error() {
		t.Errorf("fetched %v", results)
	}

	none, err := (&Delivery{Catalog: c}).Fetch(ctx, []string{"market-data"}, []string{"*"})
	if err != nil || len(none) != 1 || !errors.Is(none[0].Err, ErrNoVault) {
		t.Errorf("without a vault: %+v %v", none, err)
	}
	if got, _ := d.Fetch(ctx, nil, []string{"*"}); len(got) != 0 {
		t.Errorf("nothing chosen fetched %+v", got)
	}
}
