package migrations

import "github.com/gails/gails/migrate"

var createPosts = migrate.Migration{
	Version: 20261202000002,
	Name:    "create_posts",
	Up: func(b *migrate.Builder) {
		b.CreateTable("posts", func(t *migrate.Table) {
			t.References("users").OnDelete("CASCADE")
			t.String("title").Limit(200)
			t.Text("body")
			t.DateTime("published_at").Null().Index()
			t.Timestamps()
			t.SoftDelete()
		})
	},
}
