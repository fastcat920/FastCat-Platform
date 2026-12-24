// Package supportai implements the FastCat-Support document, retrieval and
// model protocols for the platform. It has no access to accounts or chats.
package supportai

import (
	"encoding/csv"
	"encoding/json"
	"errors"
	"math"
	"regexp"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"fastcat.local/platform/api"
	"golang.org/x/net/html"
)

// Match FastCat-Support's 700 character chunks and 100 character overlap.
// Count Unicode code points so a chunk never contains a split multibyte rune.
func Chunks(body string) []string {
	text := []rune(strings.TrimSpace(strings.ReplaceAll(body, "\r\n", "\n")))
	var chunks []string
	for start := 0; start < len(text); start += 600 {
		end := min(start+700, len(text))
		chunks = append(chunks, string(text[start:end]))
		if end == len(text) {
			break
		}
	}
	return chunks
}

var words = regexp.MustCompile(`[a-z0-9]+|[\p{Han}]+`)

func terms(text string, visit func(string)) {
	for _, word := range words.FindAllString(strings.ToLower(text), -1) {
		first, _ := utf8.DecodeRuneInString(word)
		if !unicode.Is(unicode.Han, first) {
			visit(word)
			continue
		}
		var prev rune
		for _, r := range word {
			visit(string(r))
			if prev != 0 {
				visit(string([]rune{prev, r}))
			}
			prev = r
		}
	}
}

// BM25 uses the same tokenisation and constants as FastCat-Support/lib/knowledge.mjs.
// Scores are computed only within the authorised collection corpus.
func Rank(rows []api.KnowledgeMatch, question string, limit int) []api.KnowledgeMatch {
	results := []api.KnowledgeMatch{}
	if len(rows) == 0 {
		return results
	}
	var query []string
	df := map[string]int{}
	terms(question, func(t string) {
		if _, ok := df[t]; !ok {
			df[t] = 0
			query = append(query, t)
		}
	})
	if len(query) == 0 {
		return results
	}
	type doc struct {
		size int
		freq map[string]int
	}
	docs := make([]doc, len(rows))
	total := 0
	for i, r := range rows {
		d := &docs[i]
		d.freq = map[string]int{}
		terms(r.Name+" "+r.Body, func(t string) {
			d.size++
			if _, ok := df[t]; ok {
				d.freq[t]++
			}
		})
		total += d.size
		for t := range d.freq {
			df[t]++
		}
	}
	average := float64(max(1, total)) / float64(len(rows))
	for i, d := range docs {
		score := 0.0
		for _, term := range query {
			tf := float64(d.freq[term])
			if tf == 0 {
				continue
			}
			idf := math.Log1p((float64(len(rows)-df[term]) + 0.5) / (float64(df[term]) + 0.5))
			score += idf * tf * 2.2 / (tf + 1.2*(0.25+0.75*float64(d.size)/average))
		}
		if score > 0 {
			row := rows[i]
			row.Score = math.Round(score*10000) / 10000
			results = append(results, row)
		}
	}
	sort.SliceStable(results, func(i, j int) bool { return results[i].Score > results[j].Score })
	return results[:min(limit, len(results))]
}

type QA struct {
	Question string `json:"question"`
	Answer   string `json:"answer"`
	Category string `json:"category"`
}

var errImport = errors.New("invalid knowledge import")

// Validating the entire file up front prevents partial imports.
func ParseQA(format, input string) ([]QA, error) {
	input = strings.TrimPrefix(input, "\ufeff")
	if utf8.RuneCountInString(input) > 500000 || strings.ContainsRune(input, 0) {
		return nil, errImport
	}
	var items []QA
	switch format {
	case "json":
		if json.Unmarshal([]byte(input), &items) != nil {
			return nil, errImport
		}
	case "csv":
		reader := csv.NewReader(strings.NewReader(input))
		header, err := reader.Read()
		if err != nil {
			return nil, errImport
		}
		cols := map[string]int{}
		for i, s := range header {
			cols[strings.ToLower(strings.TrimSpace(s))] = i
		}
		q, hasQ := cols["question"]
		a, hasA := cols["answer"]
		if !hasQ || !hasA {
			return nil, errImport
		}
		records, err := reader.ReadAll()
		if err != nil {
			return nil, errImport
		}
		for _, r := range records {
			if strings.TrimSpace(strings.Join(r, "")) == "" {
				continue
			}
			v := QA{Question: r[q], Answer: r[a]}
			if c, ok := cols["category"]; ok {
				v.Category = r[c]
			}
			items = append(items, v)
		}
	default:
		return nil, errImport
	}
	if len(items) < 1 || len(items) > 100 {
		return nil, errImport
	}
	for i := range items {
		v := &items[i]
		v.Question = strings.TrimSpace(v.Question)
		v.Answer = strings.TrimSpace(v.Answer)
		v.Category = strings.TrimSpace(v.Category)
		if v.Question == "" || v.Answer == "" || utf8.RuneCountInString(v.Question) > 200 || utf8.RuneCountInString(v.Answer) > 10000 || utf8.RuneCountInString(v.Category) > 100 || strings.ContainsRune(v.Question+v.Answer+v.Category, 0) {
			return nil, errImport
		}
	}
	return items, nil
}

// Extract plain text only. Fetches are performed by the caller, never by the HTML parser.
func PageText(raw string) (string, string, error) {
	doc, e := html.Parse(strings.NewReader(raw))
	if e != nil {
		return "", "", e
	}
	var lines []string
	var line strings.Builder
	title := ""
	flush := func() {
		if t := strings.TrimSpace(line.String()); t != "" {
			lines = append(lines, t)
		}
		line.Reset()
	}
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.TextNode {
			line.WriteString(strings.Join(strings.Fields(n.Data), " "))
			line.WriteByte(' ')
			return
		}
		block := false
		if n.Type == html.ElementNode {
			switch n.Data {
			case "script", "style", "noscript", "svg", "nav", "template", "iframe", "form", "footer":
				return
			case "title":
				if n.FirstChild != nil {
					title = strings.TrimSpace(n.FirstChild.Data)
				}
				return
			case "p", "br", "div", "section", "main", "h1", "h2", "h3", "h4", "h5", "h6", "li", "tr", "article":
				block = true
				flush()
			}
		}
		for child := n.FirstChild; child != nil; child = child.NextSibling {
			walk(child)
		}
		if block {
			flush()
		}
	}
	walk(doc)
	flush()
	return title, strings.Join(lines, "\n"), nil
}
