package naming

import "testing"

func TestInflections(t *testing.T) {
	pairs := [][2]string{
		{"post", "posts"}, {"person", "people"}, {"category", "categories"}, {"box", "boxes"},
		{"status", "statuses"}, {"address", "addresses"}, {"wife", "wives"}, {"half", "halves"},
		{"matrix", "matrices"}, {"index", "indices"}, {"quiz", "quizzes"}, {"child", "children"},
		{"line_item", "line_items"}, {"news", "news"}, {"sheep", "sheep"}, {"analysis", "analyses"},
		{"bus", "buses"}, {"tomato", "tomatoes"}, {"hive", "hives"}, {"day", "days"},
		{"comment", "comments"}, {"user", "users"}, {"profile", "profiles"}, {"tag", "tags"},
		{"database", "databases"}, {"movie", "movies"}, {"Post", "Posts"},
		{"organization", "organizations"}, {"membership", "memberships"}, {"todo", "todos"},
	}
	for _, p := range pairs {
		if got := Pluralize(p[0]); got != p[1] {
			t.Errorf("Pluralize(%q) = %q, want %q", p[0], got, p[1])
		}
		if got := Singularize(p[1]); got != p[0] {
			t.Errorf("Singularize(%q) = %q, want %q", p[1], got, p[0])
		}
	}
	if Pluralize("people") != "people" || Singularize("person") != "person" {
		t.Error("already-inflected irregulars must be stable")
	}
}

func TestSnake(t *testing.T) {
	for in, want := range map[string]string{
		"LineItem": "line_item", "HTTPServer": "http_server", "UserID": "user_id",
		"user": "user", "APIKey": "api_key", "Post2Tag": "post2_tag", "already_snake": "already_snake",
	} {
		if got := Snake(in); got != want {
			t.Errorf("Snake(%q) = %q, want %q", in, got, want)
		}
	}
}
