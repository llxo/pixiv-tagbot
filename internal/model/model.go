package model

import "time"

// Tag is one Pixiv illustration tag. TranslatedName may be empty.
type Tag struct {
	Name           string
	TranslatedName string
}

// Page holds image URLs for one artwork page.
// OriginalURL is used for all downloads; PhotoURL is kept for compatibility.
type Page struct {
	PhotoURL    string
	OriginalURL string
}

// Artwork is the tagbot domain representation of a Pixiv illustration.
type Artwork struct {
	ID             int
	Type           string // illust | manga | ugoira
	Title          string
	KeywordMatched bool // validated by keyword supplement against title/caption/tags
	Author         string
	AuthorID       int
	URL            string
	Tags           []Tag
	XRestrict      int
	AIType         int
	BookmarkCount  int
	ViewCount      int
	PublishedAt    time.Time
	Pages          []Page
}
