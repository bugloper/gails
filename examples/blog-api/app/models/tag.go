package models

import (
	"context"
	"strings"

	"github.com/gails/gails/orm"
)

// Tag labels posts. Names are stored lowercased and unique.
type Tag struct {
	orm.Model
	Name string `json:"name" validate:"required,max=50"`
}

// BeforeSave normalizes the name.
func (t *Tag) BeforeSave(context.Context) error {
	t.Name = NormalizeTag(t.Name)
	return nil
}

// NormalizeTag lowercases and trims a tag name.
func NormalizeTag(name string) string { return strings.ToLower(strings.TrimSpace(name)) }

// TagCount is a tag with the number of visible posts carrying it.
type TagCount struct {
	ID         int64  `json:"id"`
	Name       string `json:"name"`
	PostsCount int64  `json:"posts_count"`
}

// TagCounts lists every tag with its post count, by name.
func TagCounts(ctx context.Context, db *orm.DB) ([]TagCount, error) {
	return orm.SQL[TagCount](ctx, db, `
		SELECT tags.id, tags.name, count(posts.id) AS posts_count
		FROM tags
		LEFT JOIN posts_tags ON posts_tags.tag_id = tags.id
		LEFT JOIN posts ON posts.id = posts_tags.post_id AND posts.deleted_at IS NULL
		GROUP BY tags.id
		ORDER BY tags.name`)
}
