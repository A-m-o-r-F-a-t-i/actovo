package office

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"sort"
	"strings"
)

const wordPart = "word/document.xml"
const wordNamespace = "http://schemas.openxmlformats.org/wordprocessingml/2006/main"
const strictWordNamespace = "http://purl.oclc.org/ooxml/wordprocessingml/main"

type wordParagraph struct {
	coords    tablePosition
	textParts []wordText
}

type tablePosition struct{ table, row, cell int }

type wordText struct {
	tagStart   int
	start, end int
	text       string
	structural bool
	keepsSpace bool
}

func (p wordParagraph) text() string {
	var text strings.Builder
	for _, part := range p.textParts {
		text.WriteString(part.text)
	}
	return text.String()
}

func parseWordParagraphs(ctx context.Context, document []byte) ([]wordParagraph, error) {
	decoder := xml.NewDecoder(bytes.NewReader(document))
	var paragraphs []wordParagraph
	var active []int
	var tables []tablePosition
	tableCount := 0
	var textRun *wordText
	var text strings.Builder
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		before := int(decoder.InputOffset())
		token, err := decoder.Token()
		if err == io.EOF {
			return paragraphs, nil
		}
		if err != nil {
			return nil, err
		}
		if chars, ok := token.(xml.CharData); ok && textRun != nil {
			text.Write(chars)
		}
		switch item := token.(type) {
		case xml.StartElement:
			if textRun != nil {
				return nil, errors.New("DOCX text run contains nested markup")
			}
			if item.Name.Space != wordNamespace && item.Name.Space != strictWordNamespace {
				continue
			}
			switch item.Name.Local {
			case "tbl":
				tableCount++
				tables = append(tables, tablePosition{table: tableCount})
			case "tr":
				if len(tables) != 0 {
					current := &tables[len(tables)-1]
					current.row++
					current.cell = 0
				}
			case "tc":
				if len(tables) != 0 {
					tables[len(tables)-1].cell++
				}
			case "p":
				paragraph := wordParagraph{}
				if len(tables) != 0 {
					paragraph.coords = tables[len(tables)-1]
				}
				active = append(active, len(paragraphs))
				paragraphs = append(paragraphs, paragraph)
			case "t":
				if len(active) != 0 {
					text.Reset()
					textRun = &wordText{tagStart: before, start: int(decoder.InputOffset())}
					for _, attribute := range item.Attr {
						if attribute.Name.Space == "http://www.w3.org/XML/1998/namespace" && attribute.Name.Local == "space" {
							textRun.keepsSpace = attribute.Value == "preserve"
						}
					}
				}
			case "tab", "br", "cr":
				if len(active) != 0 {
					character := "\n"
					if item.Name.Local == "tab" {
						character = "\t"
					}
					paragraph := &paragraphs[active[len(active)-1]]
					paragraph.textParts = append(paragraph.textParts, wordText{text: character, structural: true})
				}
			}
		case xml.EndElement:
			if item.Name.Space != wordNamespace && item.Name.Space != strictWordNamespace {
				continue
			}
			switch item.Name.Local {
			case "tbl":
				tables = tables[:len(tables)-1]
			case "p":
				active = active[:len(active)-1]
			case "t":
				if textRun != nil {
					textRun.end, textRun.text = before, text.String()
					paragraph := &paragraphs[active[len(active)-1]]
					paragraph.textParts = append(paragraph.textParts, *textRun)
					textRun = nil
				}
			}
		}
	}
}

func readWordDocument(ctx context.Context, request ReadDocumentRequest, data []byte) (map[string]any, error) {
	parts, err := officeParts(data)
	if err != nil {
		return nil, err
	}
	document, err := readOfficePart(parts, wordPart, 16<<20)
	if err != nil {
		return nil, err
	}
	paragraphs, err := parseWordParagraphs(ctx, document)
	if err != nil {
		return nil, err
	}
	start, limit := max(1, request.StartParagraph), request.Limit
	if limit <= 0 {
		limit = 20
	}
	limit = min(limit, 64)
	result := map[string]any{"format": "docx", "total_paragraphs": len(paragraphs)}
	rows := []map[string]any{}
	for index := start - 1; index < len(paragraphs) && len(rows) < limit; index++ {
		paragraph := paragraphs[index]
		row := map[string]any{"paragraph": index + 1, "text": paragraph.text()}
		if paragraph.coords.table != 0 {
			row["table"], row["row"], row["cell"] = paragraph.coords.table, paragraph.coords.row, paragraph.coords.cell
		}
		rows = append(rows, row)
	}
	if start+len(rows) <= len(paragraphs) {
		result["next_paragraph"] = start + len(rows)
	}
	result["paragraphs"] = rows
	return result, nil
}

type wordReplacement struct {
	start, end int
	data       []byte
}

func editWordDocument(ctx context.Context, request EditDocumentRequest, data []byte) ([]byte, error) {
	parts, err := officeParts(data)
	if err != nil {
		return nil, err
	}
	document, err := readOfficePart(parts, wordPart, 16<<20)
	if err != nil {
		return nil, err
	}
	paragraphs, err := parseWordParagraphs(ctx, document)
	if err != nil {
		return nil, err
	}
	replacements := []wordReplacement{}
	seen := map[int]bool{}
	for _, edit := range request.Paragraphs {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if edit.Paragraph < 1 || edit.Paragraph > len(paragraphs) || seen[edit.Paragraph] || edit.Old == "" ||
			len(edit.Old) > 4096 || len(edit.Text) > 4096 || strings.ContainsAny(edit.Text, "\r\n\t") {
			return nil, fmt.Errorf("invalid or duplicate replacement for paragraph %d", edit.Paragraph)
		}
		seen[edit.Paragraph] = true
		paragraph := paragraphs[edit.Paragraph-1]
		text := paragraph.text()
		start := strings.Index(text, edit.Old)
		if start < 0 || strings.Contains(text[start+1:], edit.Old) {
			return nil, fmt.Errorf("old text must occur exactly once in paragraph %d", edit.Paragraph)
		}
		if edit.Old == edit.Text {
			continue
		}
		end, offset, inserted := start+len(edit.Old), 0, false
		for _, run := range paragraph.textParts {
			next := offset + len(run.text)
			if next > start && offset < end && len(run.text) != 0 {
				if run.structural {
					return nil, fmt.Errorf("replacement in paragraph %d crosses a tab or line break", edit.Paragraph)
				}
				replacement := run.text[:max(0, start-offset)]
				if !inserted {
					replacement += edit.Text
					inserted = true
				}
				replacement += run.text[min(len(run.text), end-offset):]
				var escaped bytes.Buffer
				if err := xml.EscapeText(&escaped, []byte(replacement)); err != nil {
					return nil, err
				}
				replacements = append(replacements, wordReplacement{run.start, run.end, escaped.Bytes()})
				if !run.keepsSpace && strings.TrimSpace(replacement) != replacement {
					// 更新 xml:space，未触及的文本运行、样式和文档部件原样保留。
					opening := document[run.tagStart : run.start-1]
					if bytes.Contains(opening, []byte("xml:space")) {
						return nil, fmt.Errorf("replacement in paragraph %d requires preserved whitespace in a run with xml:space=default", edit.Paragraph)
					}
					replacements = append(replacements, wordReplacement{run.start - 1, run.start - 1, []byte(` xml:space="preserve"`)})
				}
			}
			offset = next
		}
	}
	if len(replacements) == 0 {
		return data, nil
	}
	sort.Slice(replacements, func(i, j int) bool { return replacements[i].start < replacements[j].start })
	var edited bytes.Buffer
	last := 0
	for _, update := range replacements {
		edited.Write(document[last:update.start])
		edited.Write(update.data)
		last = update.end
	}
	edited.Write(document[last:])
	if edited.Len() > 16<<20 {
		return nil, errors.New("updated DOCX body exceeds 16 MiB")
	}
	var output bytes.Buffer
	archive := zip.NewWriter(&output)
	for _, part := range parts {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if part.Name != wordPart {
			if err := archive.Copy(part); err != nil {
				return nil, err
			}
			continue
		}
		header := part.FileHeader
		file, err := archive.CreateHeader(&header)
		if err != nil {
			return nil, err
		}
		if _, err := file.Write(edited.Bytes()); err != nil {
			return nil, err
		}
	}
	if err := archive.Close(); err != nil {
		return nil, err
	}
	if output.Len() > MaxDocumentBytes {
		return nil, errors.New("updated document exceeds 32 MiB")
	}
	return output.Bytes(), nil
}
