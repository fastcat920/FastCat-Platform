package api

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
	Editor    string `json:"editor,omitempty"`
	Category  string `json:"category,omitempty"`
	Personal  bool   `json:"personal,omitempty"`
}
type Suggest struct {
	Thread string `json:"thread"`
}
