//go:build integration

package main

import (
	"os"
	"strings"
	"testing"
)

// pgReplayTable keeps this suite's runs apart from every other suite's, in both databases it reaches.
const pgReplayTable = "migr_e2e_pg_replay_migrations"

// pgDevDSN is the database every PostgreSQL cluster ships and no suite migrates, which a replay may fill and empty.
const pgDevDSN = "postgres://migr:migr@127.0.0.1:25417/postgres?sslmode=disable"

func TestAReplayIntoPostgresCutsAShadowTableOverUnattendedAndRollsEveryMigrationBack(t *testing.T) {
	config := shadowProjectIn(t, "postgres", defaultDSN, pgReplayTable)
	receiver, url := listening(t)

	body, err := os.ReadFile(config)
	if err != nil {
		t.Fatalf("reading migr.yaml: %v", err)
	}

	posting := string(body) + "notifications:\n  webhooks:\n    - url: " + url + "\n      format: json\n"
	if err := os.WriteFile(config, []byte(posting), 0o600); err != nil {
		t.Fatalf("writing migr.yaml: %v", err)
	}

	for range 2 {
		out, err := migrReport(t, config, "validate", "--dev-url", pgDevDSN)
		if err != nil {
			t.Fatalf("validate: %v\n%s", err, out)
		}

		for _, want := range []string{"Replayed into postgres://migr:***@127.0.0.1:25417/postgres",
			"2 migrations applied and 2 rolled back"} {
			if !strings.Contains(out, want) {
				t.Errorf("the report does not say %q:\n%s", want, out)
			}
		}
	}

	if status := migrOut(t, config, "status"); !strings.Contains(status, "has no migration history table yet") {
		t.Errorf("replaying touched the database migr.yaml names:\n%s", status)
	}

	if got := receiver.kinds(); len(got) > 0 {
		t.Errorf("a replay posted %v to the team's webhook, which only real runs may", got)
	}
}
