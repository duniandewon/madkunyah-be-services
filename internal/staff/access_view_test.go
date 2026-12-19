package staff

import (
	"encoding/json"
	"testing"

	"github.com/duniandewon/madkunyah-be-service/internal/domain"
)

func TestMyAccessView(t *testing.T) {
	a := &domain.StaffAccess{
		StaffID: "s1",
		Active:  true,
		Global:  domain.AccessScope{},
		Outlets: map[string]domain.AccessScope{
			"o2": {Roles: []string{"supervisor"}, Permissions: []string{"shift.open", "order.create"}},
			"o1": {Roles: []string{"cashier"}, Permissions: []string{"payment.record", "order.create"}},
			"o3": {},
		},
	}
	b, err := json.Marshal(myAccessView(a))
	if err != nil {
		t.Fatal(err)
	}
	want := `{"staff_id":"s1","global":{"roles":[],"permissions":[]},"outlets":[` +
		`{"outlet_id":"o1","roles":["cashier"],"permissions":["order.create","payment.record"]},` +
		`{"outlet_id":"o2","roles":["supervisor"],"permissions":["order.create","shift.open"]}]}`
	if string(b) != want {
		t.Errorf("got  %s\nwant %s", b, want)
	}
	if a.Outlets["o2"].Permissions[0] != "shift.open" {
		t.Error("view sorted the caller's access in place")
	}
}

func TestMyAccessViewGlobalOnly(t *testing.T) {
	a := &domain.StaffAccess{StaffID: "s1", Active: true,
		Global: domain.AccessScope{Roles: []string{"owner"}, Permissions: []string{"outlet.manage", "catalog.manage"}}}
	v := myAccessView(a)
	if v.Outlets == nil || len(v.Outlets) != 0 {
		t.Errorf("outlets = %#v, want empty non-nil", v.Outlets)
	}
	if v.Global.Permissions[0] != "catalog.manage" {
		t.Errorf("global permissions not sorted: %v", v.Global.Permissions)
	}
}
