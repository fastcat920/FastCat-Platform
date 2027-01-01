package plantext

import (
	"bytes"
	"net/url"
	"strconv"
	"strings"

	"github.com/yuin/goldmark"
	renderer "github.com/yuin/goldmark/renderer/html"
	"golang.org/x/net/html"
)

// Run contains only native text attributes. No markup is sent to a browser.
type Run struct {
	Align   string `json:"align,omitempty"`
	Text    string `json:"text"`
	Bold    bool   `json:"bold,omitempty"`
	Italic  bool   `json:"italic,omitempty"`
	Heading int    `json:"heading,omitempty"`
	Light   string `json:"light,omitempty"`
	Dark    string `json:"dark,omitempty"`
	Link    string `json:"link,omitempty"`
}

// Match the editor palette in apps/web/src/rich-colors.css.
var palette = map[string][2]string{
	"ink-red":    {"#cb3434", "#ff8585"},
	"ink-orange": {"#c25109", "#ffab6d"},
	"ink-gold":   {"#916900", "#f5cf58"},
	"ink-green":  {"#16813e", "#61d684"},
	"ink-teal":   {"#087b70", "#55d6bf"},
	"ink-cyan":   {"#007998", "#5dd5ed"},
	"ink-blue":   {"#1763df", "#81b6ff"},
	"ink-indigo": {"#4847ca", "#a4a5ff"},
	"ink-purple": {"#8a35c8", "#cd9aff"},
	"ink-pink":   {"#c33178", "#ff93cb"},
	"ink-brown":  {"#925137", "#e3aa8f"},
	"ink-gray":   {"#667085", "#acb6c8"},
}

// Preserve the editor's inline spans up to the inert HTML parser. Never use
// this intermediate output as HTML in a UI, even for legacy descriptions.
var markdown = goldmark.New(goldmark.WithRendererOptions(renderer.WithUnsafe()))

func attr(n *html.Node, key string) string {
	for _, a := range n.Attr {
		if a.Key == key {
			return a.Val
		}
	}
	return ""
}

func Link(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.User != nil || u.Hostname() == "" || (u.Scheme != "https" && u.Scheme != "http") || strings.ContainsAny(raw, "\r\n\t \\") {
		return ""
	}
	return u.String()
}

// The editor prefixes aligned paragraphs with an empty span. Check the
// first paragraph of a list item as well, so its marker stays with its text.
func alignment(n *html.Node) string {
	for _, value := range []string{attr(n, "align"), attr(n, "data-align")} {
		if value == "center" || value == "right" {
			return value
		}
	}
	for child := n.FirstChild; child != nil; child = child.NextSibling {
		if child.Type == html.TextNode && strings.TrimSpace(child.Data) == "" {
			continue
		}
		if child.Type == html.ElementNode {
			if child.Data == "p" && n.Data == "li" {
				return alignment(child)
			}
			if child.Data == "span" && child.FirstChild == nil {
				switch attr(child, "class") {
				case "align-center":
					return "center"
				case "align-right":
					return "right"
				}
			}
		}
		break
	}
	return ""
}

func Parse(src string) []Run {
	if strings.TrimSpace(src) == "" {
		return nil
	}
	var buf bytes.Buffer
	if markdown.Convert([]byte(src), &buf) != nil {
		return nil
	}
	return parseHTML(buf.String())
}

func parseHTML(source string) []Run {
	root, err := html.Parse(strings.NewReader(source))
	if err != nil {
		return nil
	}
	var runs []Run
	newline := false
	write := func(style Run, text string) {
		if text == "" {
			return
		}
		if newline && len(runs) > 0 {
			runs[len(runs)-1].Text += "\n"
		}
		newline = false
		style.Text = text
		runs = append(runs, style)
	}
	var walk func(*html.Node, Run)
	walk = func(n *html.Node, style Run) {
		if n.Type == html.TextNode {
			if strings.TrimSpace(n.Data) != "" || !strings.Contains(n.Data, "\n") {
				value := n.Data
				if prev := n.PrevSibling; prev != nil && prev.Type == html.ElementNode && prev.Data == "br" {
					value = strings.TrimPrefix(value, "\n")
				}
				write(style, value)
			}
			return
		}
		if n.Type != html.ElementNode && n.Type != html.DocumentNode {
			return
		}
		switch n.Data {
		case "head", "script", "style", "svg", "math", "template", "iframe", "object", "noscript", "audio", "video", "img":
			return
		case "h1", "h2", "h3", "h4", "h5", "h6":
			style.Align = alignment(n)
			style.Heading = int(n.Data[1] - '0')
			style.Bold = true
			newline = true
		case "p", "div", "blockquote", "pre":
			if n.Data == "p" || n.Data == "div" {
				style.Align = alignment(n)
			}
			if n.Parent.Data != "li" || n.PrevSibling != nil && n.PrevSibling.Type != html.TextNode {
				newline = true
			}
		case "br":
			write(Run{Align: style.Align}, "\n")
			return
		case "ol", "ul":
			i, _ := strconv.Atoi(attr(n, "start"))
			if attr(n, "start") == "" {
				i = 1
			}
			for child := n.FirstChild; child != nil; child = child.NextSibling {
				if child.Type != html.ElementNode || child.Data != "li" {
					continue
				}
				newline = true
				bullet := "• "
				if n.Data == "ol" {
					bullet = strconv.Itoa(i) + ". "
					i++
				}
				item := style
				item.Align = alignment(child)
				write(item, bullet)
				walk(child, item)
			}
			newline = true
			return
		case "b", "strong":
			style.Bold = true
		case "i", "em":
			style.Italic = true
		case "a":
			style.Link = Link(attr(n, "href"))
		case "span":
			if colors, ok := palette[attr(n, "class")]; ok {
				style.Light, style.Dark = colors[0], colors[1]
			}
		}
		for child := n.FirstChild; child != nil; child = child.NextSibling {
			walk(child, style)
		}
		switch n.Data {
		case "p", "div", "pre", "blockquote", "h1", "h2", "h3", "h4", "h5", "h6":
			newline = true
		}
	}
	walk(root, Run{})
	return runs
}
