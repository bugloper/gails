// Package naming implements the English inflections Rails uses for resource,
// route and table names: Pluralize, Singularize and Snake.
package naming

import (
	"regexp"
	"strings"
	"unicode"
)

type rule struct {
	re   *regexp.Regexp
	repl string
}

func rules(pairs ...string) []rule {
	out := make([]rule, 0, len(pairs)/2)
	for i := 0; i < len(pairs); i += 2 {
		out = append(out, rule{regexp.MustCompile("(?i)" + pairs[i]), pairs[i+1]})
	}
	return out
}

// Ordered most specific first; a subset of ActiveSupport's inflections.
var plurals = rules(
	`(quiz)$`, "${1}zes",
	`^(oxen)$`, "${1}",
	`^(ox)$`, "${1}en",
	`(matr|vert|ind)(?:ix|ex)$`, "${1}ices",
	`(x|ch|ss|sh)$`, "${1}es",
	`([^aeiouy]|qu)y$`, "${1}ies",
	`(hive)$`, "${1}s",
	`(?:([^f])fe|([lr])f)$`, "${1}${2}ves",
	`sis$`, "ses",
	`([ti])a$`, "${1}a",
	`([ti])um$`, "${1}a",
	`(buffal|tomat)o$`, "${1}oes",
	`(bu)s$`, "${1}ses",
	`(alias|status)$`, "${1}es",
	`(octop|vir)(?:us|i)$`, "${1}i",
	`(ax|test)is$`, "${1}es",
	`s$`, "s",
	`$`, "s",
)

var singulars = rules(
	`(database)s$`, "${1}",
	`(quiz)zes$`, "${1}",
	`(matr)ices$`, "${1}ix",
	`(vert|ind)ices$`, "${1}ex",
	`^(ox)en`, "${1}",
	`(alias|status)(es)?$`, "${1}",
	`(octop|vir)(us|i)$`, "${1}us",
	`^(a)x[ie]s$`, "${1}xis",
	`(cris|test)(is|es)$`, "${1}is",
	`(shoe)s$`, "${1}",
	`(o)es$`, "${1}",
	`(bus)(es)?$`, "${1}",
	`(x|ch|ss|sh)es$`, "${1}",
	`(m)ovies$`, "${1}ovie",
	`(s)eries$`, "${1}eries",
	`([^aeiouy]|qu)ies$`, "${1}y",
	`([lr])ves$`, "${1}f",
	`(tive)s$`, "${1}",
	`(hive)s$`, "${1}",
	`([^f])ves$`, "${1}fe",
	`(^analy)(sis|ses)$`, "${1}sis",
	`((a)naly|(b)a|(d)iagno|(p)arenthe|(p)rogno|(s)ynop|(t)he)(sis|ses)$`, "${1}sis",
	`([ti])a$`, "${1}um",
	`(n)ews$`, "${1}ews",
	`(ss)$`, "${1}",
	`s$`, "",
)

var irregular = map[string]string{
	"person": "people", "man": "men", "woman": "women", "child": "children",
	"sex": "sexes", "move": "moves", "zombie": "zombies", "foot": "feet",
	"tooth": "teeth", "goose": "geese", "mouse": "mice",
}

var irregularPlural = func() map[string]string {
	m := make(map[string]string, len(irregular))
	for s, p := range irregular {
		m[p] = s
	}
	return m
}()

var uncountable = map[string]bool{
	"equipment": true, "information": true, "rice": true, "money": true, "species": true,
	"series": true, "fish": true, "sheep": true, "jeans": true, "police": true, "news": true,
	"metadata": true, "data": true, "feedback": true, "staff": true,
}

// Pluralize returns the plural of an English word: "post" → "posts",
// "person" → "people", "category" → "categories". In snake_case input only
// the last word is inflected: "line_item" → "line_items".
func Pluralize(word string) string {
	return inflect(word, func(w string) string {
		if uncountable[w] {
			return w
		}
		if p, ok := irregular[w]; ok {
			return p
		}
		if _, ok := irregularPlural[w]; ok {
			return w
		}
		return apply(plurals, w)
	})
}

// Singularize returns the singular of an English word: "posts" → "post",
// "people" → "person", "categories" → "category".
func Singularize(word string) string {
	return inflect(word, func(w string) string {
		if uncountable[w] {
			return w
		}
		if s, ok := irregularPlural[w]; ok {
			return s
		}
		if _, ok := irregular[w]; ok {
			return w
		}
		return apply(singulars, w)
	})
}

func inflect(word string, fn func(string) string) string {
	if word == "" {
		return word
	}
	i := strings.LastIndexByte(word, '_') + 1
	head, last := word[:i], word[i:]
	lower := strings.ToLower(last)
	out := fn(lower)
	if last != lower && len(out) > 0 { // preserve a capitalized last word
		out = strings.ToUpper(out[:1]) + out[1:]
	}
	return head + out
}

func apply(rs []rule, w string) string {
	for _, r := range rs {
		if r.re.MatchString(w) {
			return r.re.ReplaceAllString(w, r.repl)
		}
	}
	return w
}

// Snake converts CamelCase to snake_case, keeping acronyms together:
// "LineItem" → "line_item", "HTTPServer" → "http_server", "UserID" → "user_id".
func Snake(s string) string {
	rs := []rune(s)
	var b strings.Builder
	b.Grow(len(s) + 4)
	for i, r := range rs {
		if unicode.IsUpper(r) {
			if i > 0 && (unicode.IsLower(rs[i-1]) || unicode.IsDigit(rs[i-1]) ||
				(i+1 < len(rs) && unicode.IsLower(rs[i+1]) && unicode.IsUpper(rs[i-1]))) {
				b.WriteByte('_')
			}
			b.WriteRune(unicode.ToLower(r))
			continue
		}
		if r == '-' || r == ' ' {
			r = '_'
		}
		b.WriteRune(r)
	}
	return b.String()
}
