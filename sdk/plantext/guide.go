package plantext

import (
	"bytes"
	"regexp"
	"strings"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/extension"
	renderer "github.com/yuin/goldmark/renderer/html"
	"golang.org/x/net/html"
)

// The editor mixes Markdown and HTML. Only emit elements and attributes
// supported by the guide reader, never the intermediate renderer output.
var guideMarkdown = goldmark.New(goldmark.WithExtensions(extension.Table, extension.Strikethrough), goldmark.WithRendererOptions(renderer.WithUnsafe()))

var guideStart = regexp.MustCompile(`(?i)^<(!doctype\s+html|html|head|body|section|article|div|p|h[1-6]|ul|ol|table|blockquote|style|details|button|img|iframe|svg)\b`)
var guideEnd = regexp.MustCompile(`(?i)</[a-z0-9]+>\s*$`)
var interactiveGuide = regexp.MustCompile(`(?i)<(style|button|dialog|img|iframe|details|fieldset|svg)\b|\s(onclick|style)\s*=`)

// Keep whole HTML documents out of Markdown's indented-code parser.
// Decode one layer only, and never unescape examples within Markdown.
func guideSource(src string) string {
	text := strings.TrimSpace(src)
	if strings.HasPrefix(text, "&lt;") {
		decoded := strings.NewReplacer("&lt;", "<", "&gt;", ">", "&quot;", "\"", "&#39;", "'").Replace(text)
		if guideStart.MatchString(decoded) && (guideEnd.MatchString(decoded) || strings.HasPrefix(decoded, "<img ")) {
			text = decoded
		}
	}
	if guideStart.MatchString(text) && (guideEnd.MatchString(text) || strings.HasPrefix(text, "<img ")) {
		return text
	}
	var raw bytes.Buffer
	if guideMarkdown.Convert([]byte(src), &raw) != nil {
		return html.EscapeString(src)
	}
	return raw.String()
}

func Guide(src string) string { return cleanGuide(guideSource(src), false) }

func cleanGuide(source string, native bool) string {
	root, err := html.Parse(strings.NewReader(source))
	if err != nil {
		return html.EscapeString(source)
	}
	var out strings.Builder
	var visit func(*html.Node)
	visit = func(n *html.Node) {
		if n.Type == html.TextNode {
			out.WriteString(html.EscapeString(n.Data))
			return
		}
		if n.Type != html.DocumentNode && n.Type != html.ElementNode || n.Namespace != "" {
			return
		}
		tag := n.Data
		switch tag {
		case "img", "iframe":
			if native {
				if href := Link(attr(n, "src")); strings.HasPrefix(href, "https://") {
					label := attr(n, "alt")
					if label == "" {
						label = attr(n, "title")
					}
					if label == "" {
						label = href
					}
					out.WriteString(`<a href="` + html.EscapeString(href) + `">` + html.EscapeString(label) + `</a><br>`)
					return
				}
			}
			if alt := attr(n, "alt"); alt != "" {
				out.WriteString(html.EscapeString(alt))
			}
			return
		case "head", "script", "style", "object", "template", "noscript", "audio", "video", "textarea", "title", "xmp", "plaintext":
			return
		case "hr", "br":
			out.WriteString("<" + tag + ">")
			return
		case "div", "section", "p", "span", "strong", "b", "i", "em", "u", "s", "del", "a", "h1", "h2", "h3", "h4", "h5", "h6", "ol", "ul", "li", "blockquote", "code", "pre", "table", "thead", "tbody", "tr", "th", "td":
			out.WriteString("<" + tag)
			var classes []string
			for _, name := range strings.Fields(attr(n, "class")) {
				switch name {
				case "align-center", "align-right", "step-header", "step-number", "step-title", "step-content", "step-description", "official-link", "official-btn":
					classes = append(classes, name)
				default:
					if _, ok := palette[name]; ok {
						classes = append(classes, name)
					}
				}
			}
			if a := alignment(n); a != "" {
				classes = append(classes, "align-"+a)
			}
			if len(classes) > 0 {
				out.WriteString(` class="` + strings.Join(classes, " ") + `"`)
			}
			if tag == "a" {
				if href := Link(attr(n, "href")); href != "" {
					out.WriteString(` href="` + html.EscapeString(href) + `"`)
				}
			}
			out.WriteByte('>')
		default:
			tag = ""
		}
		for child := n.FirstChild; child != nil; child = child.NextSibling {
			visit(child)
		}
		if tag != "" {
			out.WriteString("</" + tag + ">")
		}
	}
	visit(root)
	return out.String()
}
