package controllers

import (
	"net/http"

	"github.com/gails/gails"
	"github.com/gails/gails/examples/blog-api/app/models"
	"github.com/gails/gails/orm"
)

// TagsController serves /api/v1/tags.
type TagsController struct{ DB *orm.DB }

var _ gails.Indexer = TagsController{}

// Index lists tags with the number of posts carrying each.
func (tc TagsController) Index(c *gails.Context) error {
	tags, err := models.TagCounts(c, tc.DB)
	if err != nil {
		return err
	}
	if tags == nil {
		tags = []models.TagCount{}
	}
	return c.JSON(http.StatusOK, map[string]any{"data": tags})
}
