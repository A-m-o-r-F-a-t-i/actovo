package office

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"strings"
)

const (
	ToolReadDocument = "read_office_document"
	ToolEditDocument = "edit_office_document"
	MaxDocumentBytes = 32 << 20
	maxExpandedBytes = 128 << 20
)

type ReadDocumentRequest struct {
	Path           string `json:"path"`
	Sheet          string `json:"sheet,omitempty"`
	Range          string `json:"range,omitempty"`
	StartParagraph int    `json:"start_paragraph,omitempty"`
	Limit          int    `json:"limit,omitempty"`
}

type EditDocumentRequest struct {
	Path             string          `json:"path"`
	ExpectedRevision string          `json:"expected_revision"`
	Sheet            string          `json:"sheet,omitempty"`
	Cells            []CellEdit      `json:"cells,omitempty"`
	Paragraphs       []ParagraphEdit `json:"paragraphs,omitempty"`
}

type CellEdit struct {
	Cell    string   `json:"cell"`
	Value   *string  `json:"value,omitempty"`
	Number  *float64 `json:"number,omitempty"`
	Formula *string  `json:"formula,omitempty"`
}

type ParagraphEdit struct {
	Paragraph int    `json:"paragraph"`
	Old       string `json:"old"`
	Text      string `json:"text"`
}

func ReadDocument(ctx context.Context, request ReadDocumentRequest, data []byte) (map[string]any, error) {
	var result map[string]any
	var err error
	switch strings.ToLower(filepath.Ext(request.Path)) {
	case ".xlsx":
		if request.StartParagraph != 0 || request.Limit != 0 {
			return nil, errors.New("paragraph selectors require a DOCX document")
		}
		result, err = readWorkbook(ctx, request, data)
	case ".docx":
		if request.Sheet != "" || request.Range != "" {
			return nil, errors.New("sheet and range require an XLSX workbook")
		}
		result, err = readWordDocument(ctx, request, data)
	default:
		return nil, errors.New("office documents must have an .xlsx or .docx extension")
	}
	if err != nil {
		return nil, err
	}
	encoded, err := json.Marshal(result)
	if err != nil {
		return nil, err
	}
	if len(encoded) > 8<<10 {
		return nil, errors.New("document selection exceeds 8 KiB; narrow the cell range or paragraph count")
	}
	return result, nil
}

func EditDocument(ctx context.Context, request EditDocumentRequest, data []byte) ([]byte, error) {
	switch strings.ToLower(filepath.Ext(request.Path)) {
	case ".xlsx":
		if request.Sheet == "" || len(request.Cells) == 0 || len(request.Cells) > 128 || len(request.Paragraphs) != 0 {
			return nil, errors.New("XLSX edits require a sheet and 1–128 cells")
		}
		return editWorkbook(ctx, request, data)
	case ".docx":
		if len(request.Paragraphs) == 0 || len(request.Paragraphs) > 64 || len(request.Cells) != 0 || request.Sheet != "" {
			return nil, errors.New("DOCX edits require 1–64 paragraph replacements")
		}
		return editWordDocument(ctx, request, data)
	default:
		return nil, errors.New("office documents must have an .xlsx or .docx extension")
	}
}

func officeParts(data []byte) ([]*zip.File, error) {
	if len(data) > MaxDocumentBytes {
		return nil, errors.New("office package exceeds 32 MiB")
	}
	archive, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, err
	}
	if len(archive.File) > 4096 {
		return nil, errors.New("office package contains too many parts")
	}
	var expanded uint64
	seen := make(map[string]bool, len(archive.File))
	for _, part := range archive.File {
		if part.UncompressedSize64 > maxExpandedBytes-expanded || seen[part.Name] {
			return nil, errors.New("office package contains oversized or duplicate parts")
		}
		expanded += part.UncompressedSize64
		seen[part.Name] = true
	}
	return archive.File, nil
}

func readOfficePart(parts []*zip.File, name string, maximum int64) ([]byte, error) {
	for _, part := range parts {
		if part.Name != name {
			continue
		}
		if part.UncompressedSize64 > uint64(maximum) {
			return nil, fmt.Errorf("office part %s is too large", name)
		}
		file, err := part.Open()
		if err != nil {
			return nil, err
		}
		defer file.Close()
		data, err := io.ReadAll(io.LimitReader(file, maximum+1))
		if int64(len(data)) > maximum {
			return nil, fmt.Errorf("office part %s is too large", name)
		}
		return data, err
	}
	return nil, fmt.Errorf("office package is missing %s", name)
}
