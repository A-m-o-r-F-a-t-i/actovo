package app

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"io"
	"path/filepath"
	"strings"

	"github.com/A-m-o-r-F-a-t-i/actovo/internal/config"
	contract "github.com/A-m-o-r-F-a-t-i/actovo/internal/tool/contract"
	"github.com/A-m-o-r-F-a-t-i/actovo/internal/tool/office"
)

func officeToolSpecs() []ToolSpec {
	return []ToolSpec{
		{Name: office.ToolReadDocument, Contract: officeToolContract, Title: "Read Office document", Description: "Read XLSX sheets or selected cells, or DOCX paragraphs with table positions. Returns the revision required for editing.", Annotations: readOnlyToolAnnotations(false), Handler: typedToolHandler(office.ToolReadDocument, readOfficeDocument)},
		{Name: office.ToolEditDocument, Contract: officeToolContract, Title: "Edit Office document", Description: "Update XLSX cells or DOCX paragraph text at an inspected revision. Keep worksheet styles, untouched formulas, document formatting and an undo snapshot.", Annotations: mutatingToolAnnotations(true, false), Handler: typedToolHandler(office.ToolEditDocument, editOfficeDocument)},
		{Name: office.ToolReadPDF, Contract: officeToolContract, Title: "Read PDF page", Description: "Extract text and a layout summary from a local PDF page. Optionally attach a small PNG preview or run OCR on a scanned page.", Annotations: readOnlyToolAnnotations(false), Handler: typedToolHandler(office.ToolReadPDF, readOfficePDF)},
	}
}

func officeToolContract(name string, _ config.Config) (ToolContract, bool) {
	input := map[string]any{"path": contract.String("Path within the selected native workspace."), "sheet": contract.String("Exact XLSX worksheet name.")}
	output := map[string]any{"path": contract.String("Workspace-relative document path."), "revision": contract.String("SHA-256 revision of the current document.")}
	switch name {
	case office.ToolReadDocument:
		input["range"] = contract.String("One cell or a rectangular XLSX range such as A1:C10, covering at most 128 cells.")
		input["start_paragraph"] = contract.BoundedInteger("One-based DOCX paragraph index, including table cells.", 1, 1_000_000)
		input["limit"] = contract.BoundedInteger("Number of DOCX paragraphs to return.", 1, 64)
		output["format"] = contract.String("Document format.")
		output["sheets"] = contract.StringArray("Workbook sheet names.")
		output["sheet"] = contract.String("Selected worksheet.")
		output["cells"] = contract.ObjectArray("Selected cell coordinates, values, formulas and styles.")
		output["paragraphs"] = contract.ObjectArray("Paragraphs with text and optional one-based table positions.")
		output["total_paragraphs"] = contract.Integer("Total paragraphs in the DOCX main body.")
		output["next_paragraph"] = contract.Integer("First paragraph after the current page.")
		return newToolContract(name, contract.InputObject(input, "path"), contract.OutputObject(output, "path", "revision", "format")), true
	case office.ToolEditDocument:
		input["expected_revision"] = map[string]any{"type": "string", "pattern": "^[0-9a-f]{64}$", "description": "Use the revision from read_office_document."}
		cell := contract.InputObject(map[string]any{
			"cell": contract.String("XLSX cell coordinate."), "value": map[string]any{"type": "string", "maxLength": 4096},
			"number": map[string]any{"type": "number"}, "formula": map[string]any{"type": "string", "maxLength": 4096},
		}, "cell")
		cell["oneOf"] = []map[string]any{{"required": []string{"value"}}, {"required": []string{"number"}}, {"required": []string{"formula"}}}
		input["cells"] = map[string]any{"type": "array", "minItems": 1, "maxItems": 128, "items": cell}
		paragraph := contract.InputObject(map[string]any{
			"paragraph": contract.BoundedInteger("One-based paragraph from read_office_document.", 1, 1_000_000),
			"old":       map[string]any{"type": "string", "minLength": 1, "maxLength": 4096},
			"text":      map[string]any{"type": "string", "maxLength": 4096},
		}, "paragraph", "old", "text")
		input["paragraphs"] = map[string]any{"type": "array", "minItems": 1, "maxItems": 64, "items": paragraph}
		output["changed"] = contract.Boolean("Whether this call installed new document bytes.")
		output["undo_id"] = contract.String("Persistent workspace undo snapshot identifier.")
		return newToolContract(name, contract.InputObject(input, "path", "expected_revision"), contract.OutputObject(output, "path", "revision", "changed")), true
	case office.ToolReadPDF:
		delete(input, "sheet")
		delete(output, "revision")
		input["page"] = contract.BoundedInteger("One-based page number.", 1, 1_000_000)
		input["render"] = contract.Boolean("Attach a bounded PNG preview.")
		input["ocr"] = contract.Boolean("Use Tesseract when the page has no embedded text.")
		input["max_chars"] = contract.BoundedInteger("Maximum extracted text characters.", 1, 4096)
		output["page"] = contract.Integer("One-based page number.")
		output["text"] = contract.String("Embedded reading text or OCR output.")
		output["text_source"] = contract.String("Embedded text, OCR, or no recognized text.")
		output["layout"] = contract.StringArray("Short numbered-page layout summary in reading order.")
		output["truncated"] = contract.Boolean("Whether the text reached the requested limit.")
		output["preview_width"] = contract.Integer("Rendered preview width in pixels.")
		output["preview_height"] = contract.Integer("Rendered preview height in pixels.")
		return newToolContract(name, contract.InputObject(input, "path", "page"), contract.OutputObject(output, "path", "page", "text", "text_source", "layout", "truncated")), true
	default:
		return ToolContract{}, false
	}
}

func readOfficePDF(ctx context.Context, r *Runtime, request office.ReadPDFRequest) (Result, error) {
	file, relative, err := r.openAnalysisFile(ctx, request.Path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	request.Path = relative
	page, err := office.ReadPDFPage(ctx, request, file)
	if err != nil {
		return nil, err
	}
	result := Result{"path": relative, "page": request.Page, "text": page.Text, "text_source": page.TextSource, "layout": page.Layout, "truncated": page.Truncated}
	if len(page.PNG) != 0 {
		result["preview_width"], result["preview_height"] = page.Width, page.Height
		result["_mcp_image_base64"] = base64.StdEncoding.EncodeToString(page.PNG)
		result["_mcp_image_mime_type"] = "image/png"
	}
	return result, nil
}

func readOfficeDocument(ctx context.Context, r *Runtime, request office.ReadDocumentRequest) (Result, error) {
	root, err := r.nativeWorkspaceRoot(ctx)
	if err != nil {
		return nil, err
	}
	data, relative, revision, err := readOfficeSource(root, request.Path)
	if err != nil {
		return nil, err
	}
	request.Path = relative
	result, err := office.ReadDocument(ctx, request, data)
	if err != nil {
		return nil, err
	}
	result["path"], result["revision"] = relative, revision
	return result, nil
}

func editOfficeDocument(ctx context.Context, r *Runtime, request office.EditDocumentRequest) (Result, error) {
	root, err := r.nativeWorkspaceRoot(ctx)
	if err != nil {
		return nil, err
	}
	data, relative, revision, err := readOfficeSource(root, request.Path)
	if err != nil {
		return nil, err
	}
	if revision != request.ExpectedRevision {
		return nil, toolError("DOCUMENT_REVISION_CONFLICT", "The document changed after inspection. Read it again before editing.", "validation")
	}
	if pathOverlaps(filepath.Join(root, relative), r.cfg.AgentDockHome) {
		return nil, toolError("DOCUMENT_PATH_FORBIDDEN", "Office edits cannot target ACTOVO's internal files.", "validation")
	}
	for _, part := range strings.Split(relative, "/") {
		if strings.EqualFold(part, ".git") {
			return nil, toolError("DOCUMENT_PATH_FORBIDDEN", "Office edits cannot target Git metadata.", "validation")
		}
	}
	request.Path = relative
	updated, err := office.EditDocument(ctx, request, data)
	if err != nil {
		return nil, err
	}
	undo, changed, err := r.files.ReplaceWorkspaceFile(ctx, root, filepath.FromSlash(relative), office.ToolEditDocument, data, updated)
	if changed {
		digest := sha256.Sum256(updated)
		revision = hex.EncodeToString(digest[:])
	}
	result := Result{"path": relative, "revision": revision, "changed": changed}
	if undo.ID != "" {
		result["undo_id"] = undo.ID
	}
	return result, err
}

func readOfficeSource(root, path string) ([]byte, string, string, error) {
	file, relative, err := openWorkspaceAnalysisFile(root, path)
	if err != nil {
		return nil, "", "", err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, office.MaxDocumentBytes+1))
	if err != nil {
		return nil, "", "", err
	}
	if len(data) > office.MaxDocumentBytes {
		return nil, "", "", toolError("FILE_TOO_LARGE", "Office documents are limited to 32 MiB.", "validation")
	}
	digest := sha256.Sum256(data)
	return data, relative, hex.EncodeToString(digest[:]), nil
}
