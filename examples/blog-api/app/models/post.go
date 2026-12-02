package models

import (
	"context"
	"time"

	"github.com/gails/gails/orm"
)

// Post is a blog post. Deleting one hides it (soft delete).
type Post struct {
	orm.Model
	orm.SoftDelete
	UserID      int64      `json:"user_id" validate:"required"`
	Title       string     `json:"title" validate:"required,max=200"`
	Body        string     `json:"body"`
	PublishedAt *time.Time `json:"published_at"`
	User        *User      `json:"user,omitempty" orm:"belongs_to"`
	Comments    []Comment  `json:"comments,omitempty" orm:"has_many"`
	Tags        []Tag      `json:"tags,omitempty" orm:"many_to_many"`
}

// Published keeps posts with a publication time.
func Published(q orm.Q[Post]) orm.Q[Post] { return q.Where(PostCols.PublishedAt.IsNotNull()) }

// Drafts keeps posts without one.
func Drafts(q orm.Q[Post]) orm.Q[Post] { return q.Where(PostCols.PublishedAt.IsNull()) }

// TaggedWith keeps posts carrying the named tag.
func TaggedWith(name string) func(orm.Q[Post]) orm.Q[Post] {
	return func(q orm.Q[Post]) orm.Q[Post] {
		return q.Joins(PostAssoc.Tags).WhereSQL("tags.name = ?", name)
	}
}

// Search matches the title, case-insensitively.
func Search(term string) func(orm.Q[Post]) orm.Q[Post] {
	return func(q orm.Q[Post]) orm.Q[Post] {
		return q.WhereSQL("posts.title ILIKE ?", "%"+orm.EscapeLike(term)+"%")
	}
}

// SetTags replaces the post's tags with the named ones, creating missing
// tags. Run it in the transaction that saves the post.
func SetTags(ctx context.Context, db *orm.DB, post *Post, names []string) error {
	tags := make([]Tag, 0, len(names))
	ids := make([]int64, 0, len(names))
	seen := map[string]bool{}
	for _, n := range names {
		t := Tag{Name: NormalizeTag(n)}
		if seen[t.Name] {
			continue
		}
		seen[t.Name] = true
		if err := orm.Upsert(ctx, db, &t, TagCols.Name); err != nil {
			return err
		}
		tags = append(tags, t)
		ids = append(ids, t.ID)
	}
	if _, err := db.Exec(ctx, `DELETE FROM posts_tags WHERE post_id = $1`, post.ID); err != nil {
		return err
	}
	if len(ids) > 0 {
		if _, err := db.Exec(ctx, `INSERT INTO posts_tags (post_id, tag_id) SELECT $1, unnest($2::bigint[])`, post.ID, ids); err != nil {
			return err
		}
	}
	post.Tags = tags
	return nil
}
