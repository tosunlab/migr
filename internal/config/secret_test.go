package config

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestSecretRedaction(t *testing.T) {
	tests := []struct {
		name string
		dsn  string
		want string
	}{
		{
			name: "postgres url",
			dsn:  "postgres://user:hunter2@localhost:5432/db",
			want: "postgres://user:***@localhost:5432/db",
		},
		{
			name: "postgres url with options",
			dsn:  "postgres://user:hunter2@localhost:5432/db?sslmode=disable",
			want: "postgres://user:***@localhost:5432/db?sslmode=disable",
		},
		{
			name: "mysql dsn is not a url",
			dsn:  "user:hunter2@tcp(127.0.0.1:3306)/db",
			want: "user:***@tcp(127.0.0.1:3306)/db",
		},
		{
			name: "password in a query parameter",
			dsn:  "sqlserver://host?database=db&password=hunter2",
			want: "sqlserver://host?database=db&password=***",
		},
		{
			name: "no credentials to hide",
			dsn:  "file:./local.db",
			want: "file:./local.db",
		},
		{
			name: "user without password",
			dsn:  "postgres://user@localhost/db",
			want: "postgres://user@localhost/db",
		},
		{name: "empty", dsn: "", want: ""},
		{
			name: "keyword/value",
			dsn:  "host=db user=app password=hunter2 dbname=app",
			want: "host=db user=app password=*** dbname=app",
		},
		{
			name: "keyword/value with a quoted password and an escaped quote",
			dsn:  `host=db password='it\'s a secret' dbname=app`,
			want: "host=db password=*** dbname=app",
		},
		{
			name: "keyword/value with spaces around the equals sign",
			dsn:  "host = db password = hunter2",
			want: "host = db password = ***",
		},
		{
			name: "keyword/value client key password",
			dsn:  "host=db sslpassword=hunter2 sslmode=verify-full",
			want: "host=db sslpassword=*** sslmode=verify-full",
		},
		{
			name: "keyword/value it cannot read past",
			dsn:  "host=db password hunter2",
			want: "host=db ***",
		},
		{
			name: "url client key password",
			dsn:  "postgres://u@h/db?sslpassword=hunter2",
			want: "postgres://u@h/db?sslpassword=***",
		},
		{
			name: "url that does not parse",
			dsn:  "postgres://u:hun/ter2@h/db",
			want: "postgres://u:***@h/db",
		},
		{
			name: "mysql password holding @, / and :",
			dsn:  "app:p@ss/w:rd@tcp(127.0.0.1:3306)/db",
			want: "app:***@tcp(127.0.0.1:3306)/db",
		},
		{
			name: "mysql password holding a slash",
			dsn:  "app:s3/cret@tcp(db:3306)/app",
			want: "app:***@tcp(db:3306)/app",
		},
		{
			name: "mysql with a slash in a parameter",
			dsn:  "app:hunter2@tcp(db:3306)/app?loc=Europe/Paris",
			want: "app:***@tcp(db:3306)/app?loc=Europe/Paris",
		},
		{
			name: "mysql without a password",
			dsn:  "app@tcp(db:3306)/app",
			want: "app@tcp(db:3306)/app",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := Secret(tt.dsn).String(); got != tt.want {
				t.Errorf("String() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestSecretNeverSerialisesTheRawValue(t *testing.T) {
	const password = "hunter2"

	s := Secret("postgres://user:" + password + "@localhost/db")

	rendered := map[string]func() ([]byte, error){
		"MarshalJSON": s.MarshalJSON,
		"MarshalYAML": s.MarshalYAML,
	}

	for name, fn := range rendered {
		out, err := fn()
		if err != nil {
			t.Fatalf("%s failed: %v", name, err)
		}

		if strings.Contains(string(out), password) {
			t.Errorf("%s leaked the password: %s", name, out)
		}
	}

	if strings.Contains(s.String(), password) {
		t.Errorf("String leaked the password: %s", s)
	}
}

func TestSecretSurvivesStructMarshaling(t *testing.T) {
	const password = "hunter2"

	cfg := &Config{
		Databases: map[string]Database{
			"default": {Driver: "postgres", DSN: Secret("postgres://u:" + password + "@h/db")},
		},
	}

	out, err := json.Marshal(cfg)
	if err != nil {
		t.Fatalf("marshaling config: %v", err)
	}

	if strings.Contains(string(out), password) {
		t.Errorf("marshaling the whole config leaked the password: %s", out)
	}
}

func TestSecretRevealReturnsTheUsableValue(t *testing.T) {
	const dsn = "postgres://user:hunter2@localhost/db"

	if got := Secret(dsn).Reveal(); got != dsn {
		t.Errorf("Reveal() = %q, want the unredacted value", got)
	}
}

func TestADecodeErrorNeverPrintsWhatAVariableHeld(t *testing.T) {
	const password = "hunter2"

	lookup := func(name string) (string, bool) {
		return map[string]string{"PGDSN": "postgres://app:" + password + "@db/app"}[name], name == "PGDSN"
	}

	src := "version: 1\ndatabases:\n  default:\n    driver: postgres\n    dsn: x\nlock:\n  timeout: ${PGDSN}\n"

	_, err := parse([]byte(src), "migr.yaml", lookup)
	if err == nil {
		t.Fatal("a dsn in a duration field loaded")
	}

	if strings.Contains(err.Error(), password) || !strings.Contains(err.Error(), `"${PGDSN}"`) {
		t.Errorf("the error printed the variable's value, or not the reference the file wrote: %v", err)
	}
}
