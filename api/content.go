package api

import "strings"

type Article struct {
	ID        string `json:"id"`
	Kind      string `json:"kind"`
	Title     string `json:"title"`
	Body      string `json:"body"`
	Published bool   `json:"published"`
	Revision  int64  `json:"revision"`
	Updated   int64  `json:"updated"`
	Locale    string `json:"locale,omitempty"`
	Audience  string `json:"audience,omitempty"`
	Starts    int64  `json:"starts,omitempty"`
	TitleEN   string `json:"title_en,omitempty"`
	BodyEN    string `json:"body_en,omitempty"`
	Editor    string `json:"editor,omitempty"`
	Category  string `json:"category,omitempty"`
	Personal  bool   `json:"personal,omitempty"`
}

// ReaderText uses field-level fallback for older documents.
func (a Article) ReaderText(english bool) (string, string) {
	title, body := a.Title, a.Body
	if english {
		if strings.TrimSpace(a.TitleEN) != "" {
			title = a.TitleEN
		}
		if strings.TrimSpace(a.BodyEN) != "" {
			body = a.BodyEN
		}
	}
	return title, body
}

type Suggest struct {
	Thread string `json:"thread"`
}
