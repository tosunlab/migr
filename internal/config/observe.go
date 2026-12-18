package config

import (
	"encoding/json"
	"fmt"
	"net"
	"net/url"
	"slices"
)

// Notifications says where migr tells operators about a run they are not watching.
type Notifications struct {
	// Webhooks are the receivers each event is posted to.
	Webhooks []Webhook `yaml:"webhooks" json:"webhooks,omitempty"`
}

// Webhook is one receiver: where it is, what it reads, and which events it wants.
type Webhook struct {
	// URL is where the event is posted, a secret because a chat webhook's path is its credential.
	URL Endpoint `yaml:"url" json:"url"`
	// Format is the payload's shape, slack unless the document says json.
	Format WebhookFormat `yaml:"format" json:"format"`
	// Events are the kinds posted, every kind unless the document names some.
	Events []Event `yaml:"events" json:"events"`
}

// WebhookFormat is the shape of what a webhook is posted.
type WebhookFormat string

// The two payloads a webhook may take.
const (
	// WebhookSlack is {"text": ...}, which Slack, Mattermost and Rocket.Chat incoming webhooks read.
	WebhookSlack WebhookFormat = "slack"
	// WebhookJSON is the event as fields, for a receiver of the operator's own.
	WebhookJSON WebhookFormat = "json"
)

// webhookFormats lists every payload, in the order a refusal names them.
var webhookFormats = []WebhookFormat{WebhookSlack, WebhookJSON}

// Event is one kind of moment a webhook may be told about.
type Event string

// The three moments an operator not watching a terminal needs to hear about.
const (
	// EventHold is a shadow-table migration starting to wait for its cutover to be confirmed.
	EventHold Event = "hold"
	// EventCutover is a shadow-table migration's copy replacing the original table.
	EventCutover Event = "cutover"
	// EventFailure is a command that changes a database failing.
	EventFailure Event = "failure"
)

// events lists every event, in the order a refusal names them and a default subscribes to them.
var events = []Event{EventHold, EventCutover, EventFailure}

// Events returns every event a webhook may subscribe to, as a copy.
func Events() []Event {
	return slices.Clone(events)
}

// Wants reports whether this webhook is told about one kind of event.
func (w Webhook) Wants(e Event) bool {
	return slices.Contains(w.Events, e)
}

// Metrics says where migr serves what a run is doing, for a Prometheus server to scrape.
type Metrics struct {
	// Listen is the address /metrics is served on while a command runs, and empty serves nothing.
	Listen string `yaml:"listen" json:"listen,omitempty"`
}

// Endpoint is a URL whose rendered forms keep its scheme and host and hide the rest.
type Endpoint string

// Reveal returns the whole URL, for posting to it.
func (e Endpoint) Reveal() string { return string(e) }

// String renders the URL with its path and query, where a chat webhook keeps its token, replaced.
func (e Endpoint) String() string {
	parsed, err := url.Parse(string(e))
	if err != nil || parsed.Host == "" {
		return redactedMark
	}

	return parsed.Scheme + "://" + parsed.Host + "/" + redactedMark
}

// MarshalYAML renders the redacted form.
func (e Endpoint) MarshalYAML() ([]byte, error) {
	return json.Marshal(e.String())
}

// MarshalJSON renders the redacted form.
func (e Endpoint) MarshalJSON() ([]byte, error) {
	return json.Marshal(e.String())
}

// setObserveDefaults posts slack-format payloads of every event where a webhook names neither.
func setObserveDefaults(cfg *Config) {
	for i := range cfg.Notifications.Webhooks {
		hook := &cfg.Notifications.Webhooks[i]

		if hook.Format == "" {
			hook.Format = WebhookSlack
		}

		if len(hook.Events) == 0 {
			hook.Events = Events()
		}
	}
}

// validateObserve checks every webhook and the metrics address, so a typo fails before a run rather than silently.
func validateObserve(v *validator, cfg *Config) {
	for i, hook := range cfg.Notifications.Webhooks {
		path := fmt.Sprintf("notifications.webhooks[%d]", i)

		if parsed, err := url.Parse(hook.URL.Reveal()); err != nil || parsed.Host == "" ||
			(parsed.Scheme != "http" && parsed.Scheme != "https") {
			v.add(path+".url", "is not an http or https URL, so nothing could be posted to it")
		}

		if !contains(webhookFormats, hook.Format) {
			v.add(path+".format", "%q is not valid (expected: %s)", hook.Format, join(webhookFormats))
		}

		for j, event := range hook.Events {
			at := fmt.Sprintf("%s.events[%d]", path, j)

			switch {
			case !contains(events, event):
				v.add(at, "%q is not an event migr posts (expected: %s)", event, join(events))
			case slices.Contains(hook.Events[:j], event):
				v.add(at, "%q is named twice, and once is what subscribes to it", event)
			}
		}
	}

	if listen := cfg.Metrics.Listen; listen != "" {
		if _, _, err := net.SplitHostPort(listen); err != nil {
			v.add("metrics.listen", "%q is not an address to listen on, such as :9187 or 127.0.0.1:9187", listen)
		}
	}
}
