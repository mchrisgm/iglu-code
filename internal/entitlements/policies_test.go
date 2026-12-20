package entitlements

import (
	"reflect"
	"testing"
)

func TestPoliciesListsEachPolicyThatHadASayOnce(t *testing.T) {
	fields := map[string]Field{
		"igloos.cores":  {Steps: []Step{{Layer: LayerDefault}, {Layer: LayerGrant, Policy: "Dev-Standard", PolicyID: "b", Version: 7}, {Layer: LayerRestrict, Policy: "Contractors", PolicyID: "a", Version: 2}}},
		"features.sudo": {Steps: []Step{{Layer: LayerGrant, Policy: "Dev-Standard", PolicyID: "b", Version: 7}, {Layer: LayerOverride}}},
	}
	want := []PolicyVersion{{ID: "a", Name: "Contractors", Version: 2}, {ID: "b", Name: "Dev-Standard", Version: 7}}
	if got := Policies(fields); !reflect.DeepEqual(got, want) {
		t.Errorf("Policies = %+v", got)
	}
	if got := Policies(nil); got == nil || len(got) != 0 {
		t.Errorf("no fields = %#v, want an empty list", got)
	}
}
