// Package seeds loads development data: go run ./examples/blog-api db:seed.
package seeds

import (
	"context"
	"time"

	"github.com/gails/gails/examples/blog-api/app/models"
	"github.com/gails/gails/orm"
)

// Run creates a few users, posts, tags and comments. db:seed runs it in a
// transaction.
func Run(ctx context.Context, db *orm.DB) error {
	ada := models.User{Name: "Ada", Email: "ada@example.com"}
	linus := models.User{Name: "Linus", Email: "linus@example.com"}
	for _, u := range []*models.User{&ada, &linus} {
		if err := orm.Create(ctx, db, u); err != nil {
			return err
		}
	}
	now := time.Now()
	posts := []struct {
		post models.Post
		tags []string
	}{
		{models.Post{UserID: ada.ID, Title: "Notes on the analytical engine", Body: "It weaves algebraic patterns.", PublishedAt: &now}, []string{"history", "math"}},
		{models.Post{UserID: ada.ID, Title: "Draft: Bernoulli numbers", Body: "Work in progress."}, []string{"math"}},
		{models.Post{UserID: linus.ID, Title: "Just a hobby", Body: "Won't be big and professional.", PublishedAt: &now}, []string{"os"}},
	}
	for i := range posts {
		p := &posts[i]
		if err := orm.Create(ctx, db, &p.post); err != nil {
			return err
		}
		if err := models.SetTags(ctx, db, &p.post, p.tags); err != nil {
			return err
		}
	}
	return orm.Create(ctx, db, &models.Comment{PostID: posts[0].post.ID, AuthorID: linus.ID, Body: "Fascinating."})
}
