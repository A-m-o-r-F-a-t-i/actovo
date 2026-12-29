package office

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image/png"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/A-m-o-r-F-a-t-i/actovo/internal/process"
	contract "github.com/A-m-o-r-F-a-t-i/actovo/internal/tool/contract"
)

const ToolReadPDF = "read_pdf_page"

type ReadPDFRequest struct {
	Path     string `json:"path"`
	Page     int    `json:"page"`
	Render   bool   `json:"render,omitempty"`
	OCR      bool   `json:"ocr,omitempty"`
	MaxChars int    `json:"max_chars,omitempty"`
}

type PDFPage struct {
	Text       string
	TextSource string
	Truncated  bool
	Layout     []string
	PNG        []byte
	Width      int
	Height     int
}

func ReadPDFPage(ctx context.Context, request ReadPDFRequest, source io.Reader) (PDFPage, error) {
	if request.Page < 1 || !strings.EqualFold(filepath.Ext(request.Path), ".pdf") {
		return PDFPage{}, errors.New("PDF reading requires a .pdf file and a one-based page number")
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	directory, err := os.MkdirTemp("", "actovo-pdf-*")
	if err != nil {
		return PDFPage{}, err
	}
	defer os.RemoveAll(directory)
	document := filepath.Join(directory, "document.pdf")
	file, err := os.OpenFile(document, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return PDFPage{}, err
	}
	written, err := io.Copy(file, io.LimitReader(source, MaxDocumentBytes+1))
	if err := errors.Join(err, file.Close()); err != nil {
		return PDFPage{}, err
	}
	if written > MaxDocumentBytes {
		return PDFPage{}, errors.New("PDF exceeds 32 MiB")
	}
	page := strconv.Itoa(request.Page)
	text, err := runPDFHelper(ctx, directory, "pdftotext", 1<<20, "-f", page, "-l", page, "-layout", "-enc", "UTF-8", document, "-")
	if err != nil {
		return PDFPage{}, err
	}
	result := PDFPage{Text: strings.TrimSpace(string(text)), TextSource: "embedded", Layout: []string{}}
	if result.Text == "" {
		result.TextSource = "none"
	}
	if request.OCR && result.TextSource == "none" {
		pageImage, err := runPDFHelper(ctx, directory, "pdftoppm", 4<<20, "-f", page, "-l", page, "-singlefile", "-scale-to", "2200", "-gray", "-png", document)
		if err != nil {
			return PDFPage{}, err
		}
		image := filepath.Join(directory, "page.png")
		if err := os.WriteFile(image, pageImage, 0o600); err != nil {
			return PDFPage{}, err
		}
		ocr, err := runPDFHelper(ctx, directory, "tesseract", 1<<20, image, "stdout")
		if err != nil {
			return PDFPage{}, err
		}
		if result.Text = strings.TrimSpace(string(ocr)); result.Text != "" {
			result.TextSource = "ocr"
		}
	}
	if request.Render {
		preview, err := runPDFHelper(ctx, directory, "pdftoppm", 512<<10, "-f", page, "-l", page, "-singlefile", "-scale-to", "640", "-gray", "-png", document)
		if err != nil {
			return PDFPage{}, err
		}
		if len(preview) > contract.ModelVisibleNativeAttachmentBytes {
			preview, err = runPDFHelper(ctx, directory, "pdftoppm", contract.ModelVisibleNativeAttachmentBytes, "-f", page, "-l", page, "-singlefile", "-scale-to", "384", "-gray", "-png", document)
			if err != nil {
				return PDFPage{}, err
			}
		}
		info, err := png.DecodeConfig(bytes.NewReader(preview))
		if err != nil {
			return PDFPage{}, err
		}
		result.PNG, result.Width, result.Height = preview, info.Width, info.Height
	}
	limit := request.MaxChars
	if limit <= 0 || limit > 4096 {
		limit = 4096
	}
	result.Text, result.Truncated = pdfTextPrefix(result.Text, limit)
	for _, line := range strings.Split(result.Text, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			preview, _ := pdfTextPrefix(line, 160)
			result.Layout = append(result.Layout, preview)
		}
		if len(result.Layout) == 8 {
			break
		}
	}
	return result, nil
}

func pdfTextPrefix(text string, count int) (string, bool) {
	if utf8.RuneCountInString(text) <= count {
		return text, false
	}
	for index := range text {
		if count == 0 {
			return text[:index], true
		}
		count--
	}
	return text, false
}

type boundedPDFOutput struct {
	buffer bytes.Buffer
	limit  int
}

func (b *boundedPDFOutput) Write(data []byte) (int, error) {
	if len(data) > b.limit-b.buffer.Len() {
		return 0, errors.New("PDF helper output exceeds its size limit")
	}
	return b.buffer.Write(data)
}

func runPDFHelper(ctx context.Context, directory, name string, limit int, args ...string) ([]byte, error) {
	executable, err := exec.LookPath(name)
	if err != nil {
		return nil, fmt.Errorf("PDF operation requires %s on the Core PATH: %w", name, err)
	}
	cmd := exec.CommandContext(ctx, executable, args...)
	cmd.Dir = directory
	process.Configure(cmd)
	output, diagnostic := boundedPDFOutput{limit: limit}, boundedPDFOutput{limit: 8 << 10}
	cmd.Stdout, cmd.Stderr = &output, &diagnostic
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		message, _ := pdfTextPrefix(strings.TrimSpace(diagnostic.buffer.String()), 512)
		return nil, fmt.Errorf("%s: %w %s", name, err, message)
	}
	return output.buffer.Bytes(), nil
}
