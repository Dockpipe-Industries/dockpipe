package network

import (
	"bytes"
	"errors"
	"mime"
	"net/url"
	"strings"
	"unicode/utf8"

	"golang.org/x/net/html"
)

const maxMobileBrowserLinks = 40

// The preview returns text and explicit links. The Qt view never receives
// remote markup or a URL to load through the device's network stack.
func parseMobileBrowserPage(location *url.URL, contentType string, body []byte) (MobileBrowserPage, error) {
	page := MobileBrowserPage{URL: location.String()}
	mediaType, parameters, err := mime.ParseMediaType(contentType)
	charset := strings.ToLower(parameters["charset"])
	if err != nil || (mediaType != "text/html" && mediaType != "text/plain") {
		return page, errors.New("the browser preview displays HTML and plain text documents")
	}
	if !utf8.Valid(body) || (charset != "" && charset != "utf-8" && charset != "us-ascii") {
		return page, errors.New("the browser preview requires a UTF-8 document")
	}
	if mediaType == "text/plain" {
		page.Text = string(body)
		return page, nil
	}

	document, err := html.Parse(bytes.NewReader(body))
	if err != nil {
		return page, errors.New("the HTML document could not be read")
	}

	var output strings.Builder
	var paragraphs, lines []string
	flush := func(preformatted bool) {
		text := output.String()
		if !preformatted {
			text = collapseMobileBrowserLine(text)
			if len(lines) > 0 {
				lines = append(lines, text)
				text = strings.Join(lines, "\n")
				lines = nil
			}
		}
		if text != "" {
			paragraphs = append(paragraphs, text)
		}
		output.Reset()
	}

	var visit func(*html.Node, bool)
	visit = func(node *html.Node, preformatted bool) {
		if node.Type == html.TextNode {
			output.WriteString(node.Data)
			return
		}
		if node.Type == html.ElementNode {
			if hiddenMobileBrowserNode(node) {
				return
			}
			switch node.Data {
			case "head":
				for child := node.FirstChild; child != nil; child = child.NextSibling {
					if child.Type == html.ElementNode && child.Data == "title" {
						page.Title = mobileBrowserNodeLabel(child)
						break
					}
				}
				return
			case "br":
				if preformatted {
					output.WriteByte('\n')
				} else {
					lines = append(lines, collapseMobileBrowserLine(output.String()))
					output.Reset()
				}
				return
			case "pre":
				if !preformatted {
					flush(false)
					defer flush(true)
					preformatted = true
				}
			case "a":
				if len(page.Links) < maxMobileBrowserLinks {
					if link, ok := mobileBrowserDocumentLink(location, node); ok {
						page.Links = append(page.Links, link)
					}
				}
			}
		}

		block := !preformatted && node.Type == html.ElementNode && mobileBrowserBlock(node.Data)
		if block {
			flush(false)
		}
		for child := node.FirstChild; child != nil; child = child.NextSibling {
			visit(child, preformatted)
		}
		if block {
			flush(false)
		} else if !preformatted && node.Type == html.ElementNode && (node.Data == "td" || node.Data == "th") {
			output.WriteByte(' ')
		}
	}
	visit(document, false)
	flush(false)
	page.Text = strings.Join(paragraphs, "\n\n")
	return page, nil
}

func collapseMobileBrowserLine(text string) string {
	words := strings.FieldsFunc(text, func(character rune) bool {
		return strings.ContainsRune(" \t\r\n\f", character)
	})
	return strings.Join(words, " ")
}

func hiddenMobileBrowserNode(node *html.Node) bool {
	switch node.Data {
	case "script", "style", "template", "noscript", "iframe", "object", "svg":
		return true
	}
	dialogOpen := false
	for _, attribute := range node.Attr {
		switch attribute.Key {
		case "hidden":
			return true
		case "open":
			dialogOpen = true
		}
	}

	return node.Data == "dialog" && !dialogOpen
}

func mobileBrowserBlock(tag string) bool {
	switch tag {
	case "article", "aside", "blockquote", "dd", "div", "dt", "figcaption", "figure", "footer", "h1", "h2", "h3", "h4", "h5", "h6",
		"header", "hr", "li", "main", "nav", "p", "section", "tr":
		return true
	default:
		return false
	}
}

func mobileBrowserDocumentLink(location *url.URL, node *html.Node) (MobileBrowserLink, bool) {
	for _, attribute := range node.Attr {
		if attribute.Key != "href" {
			continue
		}
		address := strings.TrimSpace(attribute.Val)
		if address == "" || strings.HasPrefix(address, "#") || len(address) > maxMobileBrowserURL {
			return MobileBrowserLink{}, false
		}
		href, err := location.Parse(address)
		if err != nil {
			return MobileBrowserLink{}, false
		}
		if _, err := mobileBrowserURL(href.String()); err != nil {
			return MobileBrowserLink{}, false
		}
		label := mobileBrowserNodeLabel(node)
		if label == "" {
			label = href.Hostname()
		}
		return MobileBrowserLink{URL: href.String(), Label: label}, true
	}
	return MobileBrowserLink{}, false
}

func mobileBrowserNodeLabel(node *html.Node) string {
	var text strings.Builder
	var visit func(*html.Node)
	visit = func(child *html.Node) {
		if child.Type == html.TextNode {
			text.WriteString(child.Data)
			return
		}
		boundary := false
		if child.Type == html.ElementNode {
			if hiddenMobileBrowserNode(child) {
				return
			}
			if child.Data == "br" {
				text.WriteByte(' ')
				return
			}
			boundary = mobileBrowserBlock(child.Data) || child.Data == "pre" || child.Data == "td" || child.Data == "th"
		}
		if boundary {
			text.WriteByte(' ')
		}
		for nested := child.FirstChild; nested != nil; nested = nested.NextSibling {
			visit(nested)
		}
		if boundary {
			text.WriteByte(' ')
		}
	}
	visit(node)

	label := strings.Join(strings.Fields(text.String()), " ")
	for position, offset := 0, 0; offset < len(label); position++ {
		if position == 100 {
			return label[:offset] + "…"
		}
		_, width := utf8.DecodeRuneInString(label[offset:])
		offset += width
	}
	return label
}
