package migrations

import (
	"context"

	migr "github.com/tosunlab/migr/sdk/go"
)

func init() { migr.Register(InstallHstore{}) }

// InstallHstore is the fixture for the extension operations irVersion 4 added: create and drop.
type InstallHstore struct{}

// Up installs one extension at a stated version and one at the server's default.
func (m InstallHstore) Up(ctx context.Context, s *migr.Schema) error {
	if err := s.Extension("hstore").CreateVersion("1.4").Apply(ctx); err != nil {
		return err
	}

	return s.Extension("pgcrypto").Create().Apply(ctx)
}

// Down removes each extension, recording the version each was installed at so the drop can be undone.
func (m InstallHstore) Down(ctx context.Context, s *migr.Schema) error {
	if err := s.Extension("pgcrypto").Drop().WasDefault().Apply(ctx); err != nil {
		return err
	}

	return s.Extension("hstore").Drop().Was("1.4").Apply(ctx)
}
