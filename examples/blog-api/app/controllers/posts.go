package controllers

import (
	"net/http"
	"time"

	"github.com/gails/gails"
	"github.com/gails/gails/examples/blog-api/app/models"
	"github.com/gails/gails/orm"
)

// PostsController serves /api/v1/posts.
type PostsController struct{ DB *orm.DB }

var (
	_ gails.Indexer   = PostsController{}
	_ gails.Shower    = PostsController{}
	_ gails.Creator   = PostsController{}
	_ gails.Updater   = PostsController{}
	_ gails.Destroyer = PostsController{}
)

// PostParams is the body of Create and Update. Absent fields are left
// unchanged by Update; "tags" replaces the post's tags.
type PostParams struct {
	UserID    *int64    `json:"user_id"`
	Title     *string   `json:"title"`
	Body      *string   `json:"body"`
	Published *bool     `json:"published"`
	Tags      *[]string `json:"tags" validate:"omitempty,max=10"`
}

type postFilter struct {
	UserID    *int64 `query:"user_id"`
	Tag       string `query:"tag"`
	Q         string `query:"q"`
	Published *bool  `query:"published"`
}

// Index lists posts, newest first, with their author and tags.
//
//	?user_id=1  ?tag=go  ?q=title+words  ?published=true|false
//	?sort=-published_at,title  ?page=2&per_page=10
func (pc PostsController) Index(c *gails.Context) error {
	page, err := gails.PageFrom(c, 20)
	if err != nil {
		return err
	}
	sort, err := gails.SortFrom(c, "created_at", "published_at", "title")
	if err != nil {
		return err
	}
	f, err := gails.BindQuery[postFilter](c)
	if err != nil {
		return err
	}
	q := orm.Query[models.Post](pc.DB)
	if f.UserID != nil {
		q = q.Where(models.PostCols.UserID.Eq(*f.UserID))
	}
	if f.Published != nil {
		if *f.Published {
			q = q.Scope(models.Published)
		} else {
			q = q.Scope(models.Drafts)
		}
	}
	if f.Q != "" {
		q = q.Scope(models.Search(f.Q))
	}
	if f.Tag != "" {
		q = q.Scope(models.TaggedWith(models.NormalizeTag(f.Tag)))
	}
	total, err := q.Count(c)
	if err != nil {
		return err
	}
	for _, s := range sort {
		q = q.Order(order(s, map[string]orm.Order[models.Post]{
			"created_at": models.PostCols.CreatedAt.Asc(), "-created_at": models.PostCols.CreatedAt.Desc(),
			"published_at": models.PostCols.PublishedAt.Asc(), "-published_at": models.PostCols.PublishedAt.Desc(),
			"title": models.PostCols.Title.Asc(), "-title": models.PostCols.Title.Desc(),
		}))
	}
	posts, err := q.Order(models.PostCols.CreatedAt.Desc(), models.PostCols.ID.Desc()).
		Preload(models.PostAssoc.User, models.PostAssoc.Tags).
		Limit(page.Limit()).Offset(page.Offset()).
		All(c)
	if err != nil {
		return err
	}
	return c.JSON(http.StatusOK, gails.Paginate(posts, page, total))
}

// Show returns a post with its author, tags and comments.
func (pc PostsController) Show(c *gails.Context) error {
	post, err := orm.Query[models.Post](pc.DB).
		Preload(models.PostAssoc.User, models.PostAssoc.Tags, models.PostAssoc.Comments.Then(models.CommentAssoc.Author)).
		Find(c, c.Param("id"))
	if err != nil {
		return err
	}
	return c.JSON(http.StatusOK, post)
}

// Create adds a post and its tags in one transaction.
func (pc PostsController) Create(c *gails.Context) error {
	in, err := gails.Bind[PostParams](c)
	if err != nil {
		return err
	}
	var post models.Post
	in.apply(&post, time.Now())
	err = pc.DB.Tx(c, func(tx *orm.DB) error {
		if err := orm.Create(c, tx, &post); err != nil {
			return err
		}
		if in.Tags == nil {
			return nil
		}
		return models.SetTags(c, tx, &post, *in.Tags)
	})
	if err != nil {
		return err
	}
	if loc, err := c.URL("api_v1_post", post.ID); err == nil {
		c.ResponseWriter().Header().Set("Location", loc)
	}
	return c.JSON(http.StatusCreated, post)
}

// Update changes the fields present in the body.
func (pc PostsController) Update(c *gails.Context) error {
	in, err := gails.Bind[PostParams](c)
	if err != nil {
		return err
	}
	var post models.Post
	err = pc.DB.Tx(c, func(tx *orm.DB) error {
		found, err := orm.Query[models.Post](tx).ForUpdate().Find(c, c.Param("id"))
		if err != nil {
			return err
		}
		post = found
		in.apply(&post, time.Now())
		if err := orm.Update(c, tx, &post); err != nil {
			return err
		}
		if in.Tags != nil {
			return models.SetTags(c, tx, &post, *in.Tags)
		}
		return orm.Load(c, tx, &post, models.PostAssoc.Tags)
	})
	if err != nil {
		return err
	}
	return c.JSON(http.StatusOK, post)
}

// Destroy hides a post (soft delete).
func (pc PostsController) Destroy(c *gails.Context) error {
	post, err := orm.Query[models.Post](pc.DB).Find(c, c.Param("id"))
	if err != nil {
		return err
	}
	if err := orm.Delete(c, pc.DB, &post); err != nil {
		return err
	}
	return c.NoContent(http.StatusNoContent)
}

func (in PostParams) apply(p *models.Post, now time.Time) {
	if in.UserID != nil {
		p.UserID = *in.UserID
	}
	if in.Title != nil {
		p.Title = *in.Title
	}
	if in.Body != nil {
		p.Body = *in.Body
	}
	switch {
	case in.Published == nil:
	case *in.Published && p.PublishedAt == nil:
		p.PublishedAt = &now
	case !*in.Published:
		p.PublishedAt = nil
	}
}
