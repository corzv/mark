package health

import (
	"context"
	"testing"
)

func TestConnectionsCarryFixOnlyWhenNotOK(t *testing.T) {
	fix := &Action{ID: "login-x", Label: "Abrir terminal"}
	ok := func(context.Context) (string, string, string) { return OK, "me", "conectado" }
	bad := func(context.Context) (string, string, string) { return Bad, "", "falta iniciar sesión" }
	c := NewChecker([]Probe{
		{Key: "a", Group: "dev", Name: "A", Check: ok, Action: fix, Steps: []string{"x"}, Command: "a login"},
		{Key: "b", Group: "work", Name: "B", Check: bad, Action: fix, Steps: []string{"y"}, Command: "b login"},
	}, 0)
	c.refresh(context.Background())
	got := c.Connections()
	if got[0].Key != "a" || got[0].Group != "dev" || got[0].Action != nil || got[0].Steps != nil || got[0].Command != "" || got[0].Checked == "" {
		t.Fatalf("ok connection: %+v", got[0])
	}
	if got[1].Action != fix || len(got[1].Steps) != 1 || got[1].Command != "b login" || got[1].Group != "work" {
		t.Fatalf("bad connection: %+v", got[1])
	}
}
