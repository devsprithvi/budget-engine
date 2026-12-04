package ui

import (
	"strings"
	"testing"
)

func TestMarkdown(t *testing.T) {
	got := string(Markdown("## Head\n\nSome **bold** and `code` <x>.\n\n- one\n- two\n1. first"))
	for _, want := range []string{"<h3>Head</h3>", "<strong>bold</strong>", "<code>code</code>", "&lt;x&gt;", "<ul><li>one</li><li>two</li></ul><ol><li>first</li></ol>"} {
		if !strings.Contains(got, want) {
			t.Errorf("markdown output missing %q:\n%s", want, got)
		}
	}
}

func TestRewrite(t *testing.T) {
	cases := map[string]string{
		`<a href="/">`:                          `<a href="/repo/">`,
		`<a href="/calc?category=cache&amp;x=1">`: `<a href="/repo/calc/?category=cache&amp;x=1">`,
		`<a href="/category/cache">`:            `<a href="/repo/category/cache/">`,
		`<a href="/category/cache/export.csv">`: `<a href="/repo/category/cache/export.csv">`,
		`<link href="/static/app.css">`:         `<link href="/repo/static/app.css">`,
		`<a href="/api/v1/catalog.json">`:       `<a href="/repo/api/v1/catalog.json">`,
		`<form action="/calc">`:                 `<form action="/repo/calc/">`,
		`<a href="https://example.com/x">`:      `<a href="https://example.com/x">`,
		`<a href="//cdn.example.com/x">`:        `<a href="//cdn.example.com/x">`,
	}
	for in, want := range cases {
		if got := Rewrite(in, "/repo/"); got != want {
			t.Errorf("Rewrite(%s) = %s, want %s", in, got, want)
		}
	}
	if got := Rewrite(`<a href="/calc">`, "/"); got != `<a href="/calc/">` {
		t.Errorf("root base: %s", got)
	}
}
