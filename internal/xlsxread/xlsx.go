// Package xlsxread reads a bounded first worksheet from an Office Open XML workbook.
package xlsxread

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"path"
	"strconv"
	"strings"
)

const (
	maxArchiveEntry = 12 << 20
	maxColumns      = 64
)

var ErrInvalid = errors.New("invalid or unsupported xlsx workbook")

type workbookXML struct {
	Sheets []struct {
		RelID string `xml:"http://schemas.openxmlformats.org/officeDocument/2006/relationships id,attr"`
	} `xml:"sheets>sheet"`
}
type relationshipsXML struct {
	Items []struct {
		ID     string `xml:"Id,attr"`
		Target string `xml:"Target,attr"`
	} `xml:"Relationship"`
}
type sharedXML struct {
	Items []struct {
		Text string `xml:"t"`
		Runs []struct {
			Text string `xml:"t"`
		} `xml:"r"`
	} `xml:"si"`
}
type worksheetXML struct {
	Rows []struct {
		Cells []struct {
			Ref    string `xml:"r,attr"`
			Type   string `xml:"t,attr"`
			Value  string `xml:"v"`
			Inline struct {
				Text string `xml:"t"`
				Runs []struct {
					Text string `xml:"t"`
				} `xml:"r"`
			} `xml:"is"`
		} `xml:"c"`
	} `xml:"sheetData>row"`
}

// Read returns rows from the first worksheet. It limits decompressed entry size,
// worksheet rows, and columns so crafted zip bombs cannot consume unbounded RAM.
func Read(data []byte, maxRows int) ([][]string, error) {
	if len(data) == 0 || len(data) > 12<<20 || maxRows < 1 {
		return nil, ErrInvalid
	}
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, ErrInvalid
	}
	entries := make(map[string]*zip.File, len(zr.File))
	for _, f := range zr.File {
		if f.Name == "" || strings.Contains(f.Name, "..") || strings.HasPrefix(f.Name, "/") {
			continue
		}
		entries[path.Clean(f.Name)] = f
	}
	wbData, err := readEntry(entries["xl/workbook.xml"])
	if err != nil {
		return nil, ErrInvalid
	}
	var wb workbookXML
	if xml.Unmarshal(wbData, &wb) != nil || len(wb.Sheets) == 0 || wb.Sheets[0].RelID == "" {
		return nil, ErrInvalid
	}
	relData, err := readEntry(entries["xl/_rels/workbook.xml.rels"])
	if err != nil {
		return nil, ErrInvalid
	}
	var rels relationshipsXML
	if xml.Unmarshal(relData, &rels) != nil {
		return nil, ErrInvalid
	}
	target := ""
	for _, rel := range rels.Items {
		if rel.ID == wb.Sheets[0].RelID {
			target = rel.Target
			break
		}
	}
	if target == "" || strings.Contains(target, "..") {
		return nil, ErrInvalid
	}
	sheetPath := path.Clean(path.Join("xl", target))
	if strings.HasPrefix(target, "/") {
		sheetPath = strings.TrimPrefix(path.Clean(target), "/")
	}
	sheetData, err := readEntry(entries[sheetPath])
	if err != nil {
		return nil, ErrInvalid
	}
	var sheet worksheetXML
	if xml.Unmarshal(sheetData, &sheet) != nil || len(sheet.Rows) == 0 || len(sheet.Rows) > maxRows {
		return nil, fmt.Errorf("%w: worksheet rows exceed limit", ErrInvalid)
	}
	var shared []string
	if f := entries["xl/sharedStrings.xml"]; f != nil {
		b, err := readEntry(f)
		if err != nil {
			return nil, ErrInvalid
		}
		var table sharedXML
		if xml.Unmarshal(b, &table) != nil || len(table.Items) > maxRows*maxColumns {
			return nil, ErrInvalid
		}
		for _, item := range table.Items {
			text := item.Text
			if text == "" && len(item.Runs) > 0 {
				for _, run := range item.Runs {
					text += run.Text
				}
			}
			shared = append(shared, text)
		}
	}
	rows := make([][]string, 0, len(sheet.Rows))
	for _, row := range sheet.Rows {
		values := make([]string, 0)
		for _, cell := range row.Cells {
			col, err := columnIndex(cell.Ref)
			if err != nil || col >= maxColumns {
				return nil, ErrInvalid
			}
			for len(values) <= col {
				values = append(values, "")
			}
			value := cell.Value
			switch cell.Type {
			case "s":
				i, err := strconv.Atoi(value)
				if err != nil || i < 0 || i >= len(shared) {
					return nil, ErrInvalid
				}
				value = shared[i]
			case "inlineStr":
				value = cell.Inline.Text
				if value == "" && len(cell.Inline.Runs) > 0 {
					for _, run := range cell.Inline.Runs {
						value += run.Text
					}
				}
			case "str", "", "n", "b":
			default:
				return nil, ErrInvalid
			}
			values[col] = value
		}
		rows = append(rows, values)
	}
	return rows, nil
}

func readEntry(f *zip.File) ([]byte, error) {
	if f == nil || f.UncompressedSize64 > maxArchiveEntry {
		return nil, ErrInvalid
	}
	r, err := f.Open()
	if err != nil {
		return nil, err
	}
	defer r.Close()
	b, err := io.ReadAll(io.LimitReader(r, maxArchiveEntry+1))
	if err != nil || len(b) > maxArchiveEntry {
		return nil, ErrInvalid
	}
	return b, nil
}

func columnIndex(ref string) (int, error) {
	ref = strings.ToUpper(strings.TrimSpace(ref))
	col := 0
	n := 0
	for _, r := range ref {
		if r < 'A' || r > 'Z' {
			break
		}
		col = col*26 + int(r-'A'+1)
		n++
	}
	if n == 0 || col == 0 {
		return 0, ErrInvalid
	}
	return col - 1, nil
}
