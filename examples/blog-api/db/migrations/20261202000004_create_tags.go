package migrations

import "github.com/gails/gails/migrate"

var createTags = migrate.Migration{
	Version: 20261202000004,
	Name:    "create_tags",
	Up: func(b *migrate.Builder) {
		b.CreateTable("tags", func(t *migrate.Table) {
			t.String("name").Limit(50).Unique()
			t.Timestamps()
		})
		b.CreateTable("posts_tags", func(t *migrate.Table) {
			t.References("posts").OnDelete("CASCADE")
			t.References("tags").OnDelete("CASCADE")
			t.PrimaryKey("post_id", "tag_id")
		})
	},
}
