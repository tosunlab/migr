package config

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

// observing is a minimal valid document with whatever notifications and metrics blocks a test gives.
func observing(blocks string) string {
	return tenantDocument("  default:\n    driver: postgres\n    dsn: postgres://localhost/db\n") + blocks
}

func TestAWebhookNamingNeitherFormatNorEventsPostsEveryEventToSlack(t *testing.T) {
	cfg := loadString(t, observing("notifications:\n  webhooks:\n    - url: https://hooks.slack.com/services/T/B/x\n"))

	hook := cfg.Notifications.Webhooks[0]
	if hook.Format != WebhookSlack || !slices.Equal(hook.Events, Events()) {
		t.Errorf("the webhook defaulted to %q for %v, want slack for every event", hook.Format, hook.Events)
	}
}

func TestAWebhookOrMetricsAddressNoRunCouldUseIsRefused(t *testing.T) {
	cases := map[string]struct{ blocks, path, says string }{
		"a URL that is not http": {
			"notifications:\n  webhooks:\n    - url: ftp://example.com/hook\n",
			"notifications.webhooks[0].url", "not an http or https URL",
		},
		"a format nothing renders": {
			"notifications:\n  webhooks:\n    - url: https://h/x\n      format: xml\n",
			"notifications.webhooks[0].format", `"xml" is not valid`,
		},
		"an event migr never posts": {
			"notifications:\n  webhooks:\n    - url: https://h/x\n      events: [hold, success]\n",
			"notifications.webhooks[0].events[1]", "not an event migr posts",
		},
		"an event named twice": {
			"notifications:\n  webhooks:\n    - url: https://h/x\n      events: [hold, hold]\n",
			"notifications.webhooks[0].events[1]", "named twice",
		},
		"an address with no port": {
			"metrics:\n  listen: localhost\n",
			"metrics.listen", "not an address to listen on",
		},
	}

	for name, one := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := parseString(observing(one.blocks))

			said, found := fieldProblem(err, one.path)
			if !found || !strings.Contains(said, one.says) {
				t.Errorf("loading reported %v, want %s to say %q", err, one.path, one.says)
			}
		})
	}
}

func TestAWebhookURLIsPrintedWithoutTheTokenItsPathCarries(t *testing.T) {
	cfg := loadString(t, observing("notifications:\n  webhooks:\n    - url: https://hooks.slack.com/services/T0/B0/secret\n"))

	rendered, err := json.Marshal(cfg.Notifications)
	if err != nil {
		t.Fatalf("rendering: %v", err)
	}

	if strings.Contains(string(rendered), "secret") || !strings.Contains(string(rendered), "https://hooks.slack.com/***") {
		t.Errorf("migr config would print the webhook as %s", rendered)
	}

	if cfg.Notifications.Webhooks[0].URL.Reveal() != "https://hooks.slack.com/services/T0/B0/secret" {
		t.Errorf("the URL a notifier posts to lost its path")
	}
}
