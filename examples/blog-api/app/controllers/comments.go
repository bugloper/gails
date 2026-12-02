package controllers

import (
	"net/http"

	"github.com/gails/gails"
	"github.com/gails/gails/examples/blog-api/app/models"
	"github.com/gails/gails/orm"
)

// CommentsController serves /api/v1/posts/{post_id}/comments.
type CommentsController struct{ DB *orm.DB }

var (
	_ gails.Indexer   = CommentsController{}
	_ gails.Creator   = CommentsController{}
	_ gails.Destroyer = CommentsController{}
)

// CommentParams is the body of Create.
type CommentParams struct {
	AuthorID int64  `json:"author_id"`
	Body     string `json:"body"`
}

// post loads the parent post, so a missing or deleted post is a 404.
func (cc CommentsController) post(c *gails.Context) (models.Post, error) {
	return orm.Query[models.Post](cc.DB).Find(c, c.Param("post_id"))
}

// Index lists a post's comments, oldest first, with their authors.
func (cc CommentsController) Index(c *gails.Context) error {
	page, err := gails.PageFrom(c, 50)
	if err != nil {
		return err
	}
	post, err := cc.post(c)
	if err != nil {
		return err
	}
	q := orm.Query[models.Comment](cc.DB).Where(models.CommentCols.PostID.Eq(post.ID))
	total, err := q.Count(c)
	if err != nil {
		return err
	}
	comments, err := q.Order(models.CommentCols.ID.Asc()).Preload(models.CommentAssoc.Author).
		Limit(page.Limit()).Offset(page.Offset()).All(c)
	if err != nil {
		return err
	}
	return c.JSON(http.StatusOK, gails.Paginate(comments, page, total))
}

// Create adds a comment to the post.
func (cc CommentsController) Create(c *gails.Context) error {
	post, err := cc.post(c)
	if err != nil {
		return err
	}
	in, err := gails.Bind[CommentParams](c)
	if err != nil {
		return err
	}
	comment := models.Comment{PostID: post.ID, AuthorID: in.AuthorID, Body: in.Body}
	if err := orm.Create(c, cc.DB, &comment); err != nil {
		return err
	}
	return c.JSON(http.StatusCreated, comment)
}

// Destroy deletes one of the post's comments.
func (cc CommentsController) Destroy(c *gails.Context) error {
	post, err := cc.post(c)
	if err != nil {
		return err
	}
	comment, err := orm.Query[models.Comment](cc.DB).Where(models.CommentCols.PostID.Eq(post.ID)).Find(c, c.Param("id"))
	if err != nil {
		return err
	}
	if err := orm.Delete(c, cc.DB, &comment); err != nil {
		return err
	}
	return c.NoContent(http.StatusNoContent)
}
