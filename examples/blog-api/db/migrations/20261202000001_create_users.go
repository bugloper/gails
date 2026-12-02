package migrations

import "github.com/gails/gails/migrate"

var createUsers = migrate.Migration{
	Version: 20261202000001,
	Name:    "create_users",
	Up: func(b *migrate.Builder) {
		b.CreateTable("users", func(t *migrate.Table) {
			t.String("name").Limit(100)
			t.String("email").Limit(255).Unique()
			t.Timestamps()
		})
	},
}
