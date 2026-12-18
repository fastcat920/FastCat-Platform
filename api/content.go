package api

type Article struct {
	ID        string `json:"id"`
	Kind      string `json:"kind"`
	Title     string `json:"title"`
	Body      string `json:"body"`
	Published bool   `json:"published"`
	Revision  int64  `json:"revision"`
	Updated   int64  `json:"updated"`
}
type Suggest struct {
	Thread string `json:"thread"`
}
