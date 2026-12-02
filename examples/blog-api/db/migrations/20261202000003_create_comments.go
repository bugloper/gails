package migrations

import "github.com/gails/gails/migrate"

var createComments = migrate.Migration{
	Version: 20261202000003,
	Name:    "create_comments",
	Up: func(b *migrate.Builder) {
		b.CreateTable("comments", func(t *migrate.Table) {
			t.References("posts").OnDelete("CASCADE")
			t.BigInt("author_id").References("users").OnDelete("CASCADE").Index()
			t.Text("body")
			t.Timestamps()
		})
	},
}
