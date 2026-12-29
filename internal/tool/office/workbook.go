package office

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/xuri/excelize/v2"
)

func openWorkbook(data []byte) (*excelize.File, error) {
	if _, err := officeParts(data); err != nil {
		return nil, err
	}
	return excelize.OpenReader(bytes.NewReader(data), excelize.Options{UnzipSizeLimit: maxExpandedBytes, UnzipXMLSizeLimit: 4 << 20})
}

func readWorkbook(ctx context.Context, request ReadDocumentRequest, data []byte) (map[string]any, error) {
	workbook, err := openWorkbook(data)
	if err != nil {
		return nil, err
	}
	defer workbook.Close()
	sheets := workbook.GetSheetList()
	result := map[string]any{"format": "xlsx", "sheets": sheets}
	if request.Range == "" && request.Sheet == "" {
		return result, nil
	}
	if index, err := workbook.GetSheetIndex(request.Sheet); err != nil || index < 0 {
		return nil, fmt.Errorf("workbook has no sheet %q", request.Sheet)
	}
	first, last, found := strings.Cut(request.Range, ":")
	if !found {
		last = first
	}
	left, top, err := excelize.CellNameToCoordinates(first)
	if err != nil {
		return nil, err
	}
	right, bottom, err := excelize.CellNameToCoordinates(last)
	if err != nil || right < left || bottom < top || int64(right-left+1)*int64(bottom-top+1) > 128 {
		return nil, errors.New("cell range must be rectangular and contain at most 128 cells")
	}
	cells := make([]map[string]any, 0, (right-left+1)*(bottom-top+1))
	for row := top; row <= bottom; row++ {
		for col := left; col <= right; col++ {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			name, err := excelize.CoordinatesToCellName(col, row)
			if err != nil {
				return nil, err
			}
			value, err := workbook.GetCellValue(request.Sheet, name)
			if err != nil {
				return nil, err
			}
			formula, err := workbook.GetCellFormula(request.Sheet, name)
			if err != nil {
				return nil, err
			}
			style, err := workbook.GetCellStyle(request.Sheet, name)
			if err != nil {
				return nil, err
			}
			cells = append(cells, map[string]any{"cell": name, "value": value, "formula": formula, "style": style})
		}
	}
	result["sheet"], result["cells"] = request.Sheet, cells
	return result, nil
}

func editWorkbook(ctx context.Context, request EditDocumentRequest, data []byte) ([]byte, error) {
	workbook, err := openWorkbook(data)
	if err != nil {
		return nil, err
	}
	defer workbook.Close()
	if index, err := workbook.GetSheetIndex(request.Sheet); err != nil || index < 0 {
		return nil, fmt.Errorf("workbook has no sheet %q", request.Sheet)
	}
	seen := make(map[string]bool, len(request.Cells))
	for _, edit := range request.Cells {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		col, row, err := excelize.CellNameToCoordinates(edit.Cell)
		if err != nil {
			return nil, err
		}
		cell, err := excelize.CoordinatesToCellName(col, row)
		if err != nil || seen[cell] {
			return nil, fmt.Errorf("invalid or duplicate cell %q", edit.Cell)
		}
		seen[cell] = true
		switch {
		case edit.Value != nil && edit.Number == nil && edit.Formula == nil && len(*edit.Value) <= 4096:
			err = workbook.SetCellStr(request.Sheet, cell, *edit.Value)
		case edit.Number != nil && edit.Value == nil && edit.Formula == nil:
			err = workbook.SetCellFloat(request.Sheet, cell, *edit.Number, -1, 64)
		case edit.Formula != nil && edit.Value == nil && edit.Number == nil && strings.HasPrefix(*edit.Formula, "=") && len(*edit.Formula) > 1 && len(*edit.Formula) <= 4096:
			err = workbook.SetCellFormula(request.Sheet, cell, *edit.Formula)
		default:
			return nil, fmt.Errorf("cell %s needs one bounded value, number or formula starting with =", cell)
		}
		if err != nil {
			return nil, err
		}
	}
	buffer, err := workbook.WriteToBuffer()
	if err != nil {
		return nil, err
	}
	if buffer.Len() > MaxDocumentBytes {
		return nil, errors.New("updated workbook exceeds 32 MiB")
	}
	return buffer.Bytes(), nil
}
