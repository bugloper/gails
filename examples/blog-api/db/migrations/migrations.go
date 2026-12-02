// Package migrations holds the blog's schema migrations. Each file declares
// one migrate.Migration; All lists them for the db:* commands.
package migrations

import "github.com/gails/gails/migrate"

// All is every migration. The migrator sorts them by version.
var All = []migrate.Migration{
	createUsers,
	createPosts,
	createComments,
	createTags,
}
