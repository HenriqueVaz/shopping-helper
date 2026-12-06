// Package stores reads the four supermarkets' websites: where their sitemaps are, which URLs are
// products, and how to turn a product page into a domain.ProductSnapshot. Each store implements
// app.Source. Parsers are tested on saved pages in testdata/; never fetch live pages in tests.
package stores

import (
	"bytes"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/HenriqueVaz/shopping-helper/backend/internal/app"
	"github.com/HenriqueVaz/shopping-helper/backend/internal/domain"
	"github.com/PuerkitoBio/goquery"
	"golang.org/x/net/html"
)

// All returns every supported store, in a stable order.
func All() []app.Source {
	return []app.Source{Continente{}, PingoDoce{}, Auchan{}, Lidl{}}
}

// ParseError means a page did not contain the data we expected (layout change, block page...).
type ParseError struct{ Msg string }

func (e *ParseError) Error() string { return e.Msg }

func parseErr(format string, args ...any) error {
	return &ParseError{Msg: fmt.Sprintf(format, args...)}
}

// site holds what every store has: an id, a sitemap and a product-URL pattern with groups
// "slug" and "sku".
type site struct {
	id      string
	sitemap string
	urlRe   *regexp.Regexp
}

func (s site) catalogueEntry(url string) (domain.CatalogueEntry, bool) {
	m := s.urlRe.FindStringSubmatch(url)
	if m == nil {
		return domain.CatalogueEntry{}, false
	}
	return domain.CatalogueEntry{Store: s.id, SKU: m[s.urlRe.SubexpIndex("sku")], URL: url,
		Name: domain.NameFromSlug(m[s.urlRe.SubexpIndex("slug")])}, true
}

func productSitemaps(urls []string, marker string) []string {
	out := []string{}
	for _, u := range urls {
		if strings.Contains(u, marker) {
			out = append(out, u)
		}
	}
	return out
}

// ---------- helpers shared by the parsers ----------

type jsonObj = map[string]any

func parse(page string) *goquery.Document {
	doc, _ := goquery.NewDocumentFromReader(strings.NewReader(page)) // reading a string never fails
	return doc
}

func decodeJSON(raw string) (any, bool) {
	dec := json.NewDecoder(strings.NewReader(raw))
	dec.UseNumber() // keep prices exact
	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, false
	}
	return v, true
}

// jsonLDProduct returns the first schema.org Product in the page's JSON-LD, or nil.
func jsonLDProduct(doc *goquery.Document) jsonObj {
	var found jsonObj
	doc.Find(`script[type="application/ld+json"]`).EachWithBreak(func(_ int, s *goquery.Selection) bool {
		data, ok := decodeJSON(s.Text())
		if !ok {
			return true
		}
		list, isList := data.([]any)
		if !isList {
			list = []any{data}
		}
		for _, item := range list {
			if obj, ok := item.(jsonObj); ok && obj["@type"] == "Product" {
				found = obj
				return false
			}
		}
		return true
	})
	return found
}

// jsonAttr reads a JSON object stored in an HTML attribute.
func jsonAttr(s *goquery.Selection, attr string) jsonObj {
	raw, ok := s.Attr(attr)
	if !ok || raw == "" {
		return nil
	}
	v, _ := decodeJSON(raw)
	obj, _ := v.(jsonObj)
	return obj
}

// firstItem returns obj["items"][0] (an analytics payload), or nil.
func firstItem(obj jsonObj) jsonObj {
	items, _ := obj["items"].([]any)
	if len(items) == 0 {
		return nil
	}
	item, _ := items[0].(jsonObj)
	return item
}

// text is the whitespace-collapsed text of the first match, or "".
func text(s *goquery.Selection, selector string) string {
	return nodeText(s.Find(selector).First())
}

// nodeText joins a selection's text nodes with spaces and collapses whitespace.
func nodeText(s *goquery.Selection) string {
	var b bytes.Buffer
	for _, n := range s.Nodes {
		var walk func(*html.Node)
		walk = func(n *html.Node) {
			if n.Type == html.TextNode {
				b.WriteString(n.Data)
				b.WriteByte(' ')
			}
			for c := n.FirstChild; c != nil; c = c.NextSibling {
				walk(c)
			}
		}
		walk(n)
	}
	return strings.Join(strings.Fields(b.String()), " ")
}

func firstOffer(product jsonObj) jsonObj {
	switch o := product["offers"].(type) {
	case jsonObj:
		return o
	case []any:
		if len(o) > 0 {
			if first, ok := o[0].(jsonObj); ok {
				return first
			}
		}
	}
	return jsonObj{}
}

// str returns a JSON value (or a list's first element) as trimmed text, or "".
func str(v any) string {
	if list, ok := v.([]any); ok {
		if len(list) == 0 {
			return ""
		}
		v = list[0]
	}
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return strings.TrimSpace(x)
	case json.Number:
		return x.String()
	default:
		return strings.TrimSpace(fmt.Sprint(x))
	}
}

// first returns the first non-empty string.
func first(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}

func opt(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func brandName(product jsonObj) string {
	if b, ok := product["brand"].(jsonObj); ok {
		return str(b["name"])
	}
	return str(product["brand"])
}

var nonDigit = regexp.MustCompile(`\D`)

// cleanEAN keeps a barcode only when it has a valid GTIN length.
func cleanEAN(v any) *string {
	digits := nonDigit.ReplaceAllString(str(v), "")
	switch len(digits) {
	case 8, 12, 13, 14:
		return &digits
	}
	return nil
}

// price reads a JSON or text price; zero counts as missing.
func price(v any) *domain.Decimal {
	d, ok := domain.ParsePrice(str(v))
	if !ok || d.IsZero() {
		return nil
	}
	return &d
}

func orPrice(a, b *domain.Decimal) *domain.Decimal {
	if a != nil {
		return a
	}
	return b
}

var dateRangeEnd = regexp.MustCompile(`(\d{1,2})/(\d{1,2})/(\d{4})\s*$`)

// endDate reads the last date of "de 26/11/2026 a 2/12/2026".
func endDate(s string) *time.Time {
	m := dateRangeEnd.FindStringSubmatch(strings.TrimSpace(s))
	if m == nil {
		return nil
	}
	t, err := time.Parse("2/1/2006", m[1]+"/"+m[2]+"/"+m[3])
	if err != nil {
		return nil
	}
	return &t
}

func setUnitPrice(s *domain.ProductSnapshot, text string) {
	if up, unit, ok := domain.ParseUnitPrice(text); ok {
		s.UnitPrice, s.Unit = &up, &unit
	}
}

func available(offer jsonObj) bool {
	return !strings.Contains(str(offer["availability"]), "OutOfStock")
}
