//go:build integration

package main

import (
	"strings"
	"testing"

	"github.com/tosunlab/migr/internal/driver"
	"github.com/tosunlab/migr/internal/engine"
	"github.com/tosunlab/migr/internal/history"
)

// retireTable keeps this suite's history apart from every other suite's.
const retireTable = "migr_e2e_retire_migrations"

func TestMigrRetireDropsTheOriginalACutoverKeptAndForgetsIt(t *testing.T) {
	config := shadowProjectIn(t, "mysql", mysql80DSN, retireTable)
	conn := mysqlSession(t, retireTable)
	retired := engine.RetiredName("e2e_shadow_people", shadowVersion)

	t.Cleanup(func() {
		retireLeft(t, conn)

		if err := migr(t, config, "down", "--step", "2"); err != nil {
			t.Errorf("leaving the server as this suite found it: %v", err)
		}
	})

	if out := migrOut(t, config, "up", "--unattended"); !strings.Contains(out, "cut over unattended, ") {
		t.Fatalf("the unattended up did not cut over:\n%s", out)
	}

	listed := migrOut(t, config, "retire")
	for _, want := range []string{"e2e_shadow_people kept as " + retired, "cut over ", "migr retire VERSION drops one"} {
		if !strings.Contains(listed, want) {
			t.Errorf("migr retire does not list %q:\n%s", want, listed)
		}
	}

	if _, found, err := conn.(driver.Sizer).TableSize(t.Context(), retired); err != nil || !found {
		t.Fatalf("the cutover kept no %s to retire (%v)", retired, err)
	}

	previewed := migrOut(t, config, "retire", shadowVersion, "--dry-run")
	if !strings.Contains(previewed, "would drop "+retired) || !strings.Contains(previewed, "nothing ran: --dry-run") {
		t.Errorf("the dry run says:\n%s", previewed)
	}

	if _, found, _ := conn.(driver.Sizer).TableSize(t.Context(), retired); !found {
		t.Fatalf("a dry run dropped %s", retired)
	}

	dropped := migrOut(t, config, "retire", shadowVersion)
	if !strings.Contains(dropped, "dropped "+retired) || !strings.Contains(dropped, "no original is kept") {
		t.Errorf("the retirement says:\n%s", dropped)
	}

	if _, found, err := conn.(driver.Sizer).TableSize(t.Context(), retired); err != nil || found {
		t.Errorf("%s is still on the server after migr retire (%v)", retired, err)
	}

	states, err := conn.History().(history.Shadows).ShadowStates(t.Context())
	if _, kept := history.FindShadow(states, shadowVersion); err != nil || kept {
		t.Errorf("the shadow-table state outlived the retirement (%v)", err)
	}

	if state := stateOf(t, migrOut(t, config, "status"), "index_e2e_shadow_people"); state != "applied" {
		t.Errorf("retiring the original moved the migration to %q, want applied", state)
	}
}
