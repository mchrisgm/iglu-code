package downloads

import (
	"context"
	"strings"
	"testing"
)

func TestScannerWarnsAboutSecretsUnderTheOwnersRules(t *testing.T) {
	rules := Rules{DLPScan: "secrets"}
	s := &Service{Policy: func(context.Context, string, string) (Rules, []string, error) { return rules, nil, nil }}
	scan, err := s.Scanner(t.Context(), "owner")
	if err != nil {
		t.Fatal(err)
	}
	key := "AKIA" + "QYLPMN5HFIQR7XKB"
	found := scan("app.js", []byte("var id = '"+key+"'\n"))
	if len(found) == 0 || found[0].File != "app.js" || strings.Contains(found[0].Masked, key[4:12]) {
		t.Errorf("found %+v", found)
	}
	if found := scan("ok.js", []byte("var x = 1\n")); len(found) != 0 {
		t.Errorf("a clean file: %+v", found)
	}
	rules.DLPScan = "off"
	if scan, err := s.Scanner(t.Context(), "owner"); err != nil || scan != nil {
		t.Errorf("no scan asked for: %v %v", scan != nil, err)
	}
}
