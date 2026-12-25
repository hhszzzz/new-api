package requestmedia

import (
	"bytes"
	"compress/zlib"
	"io"

	"github.com/ledongthuc/pdf"
)

// readStream reads at most limit decompressed bytes of a stream; false when
// the library cannot decode it, or when its decoding would pass the filter
// or column bounds, which marks the stream refused. The filters and their
// parameters are read through the library, as its decoder reads them, so a
// value behind a reference counts as the decoder will see it.
func (e *pdfExtractor) readStream(stream pdf.Value, limit int) (data []byte, ok bool) {
	defer func() {
		if recover() != nil {
			data, ok = nil, false
			e.failed = true
		}
	}()
	filter, parameters := stream.Key("Filter"), stream.Key("DecodeParms")
	bounded := true
	switch filter.Kind() {
	case pdf.Name:
		bounded = pdfColumnsBounded(parameters)
	case pdf.Array:
		// Each filter of an array takes the parameters at its own index.
		bounded = filter.Len() <= maxPDFFilters
		for index := 0; index < filter.Len() && bounded; index++ {
			bounded = pdfColumnsBounded(parameters.Index(index))
		}
	}
	if !bounded {
		e.refused = true
		return nil, false
	}
	reader := stream.Reader()
	defer reader.Close()
	data, err := io.ReadAll(io.LimitReader(reader, int64(limit)))
	if err != nil {
		if len(data) > 0 {
			e.cut = true
		} else {
			e.failed = true
		}
	}
	return data, err == nil || len(data) > 0
}

// pdfColumnsBounded reports whether the decode parameters of one filter,
// read through the library, keep the buffers its PNG predictor sizes by
// /Columns within maxPDFColumns.
func pdfColumnsBounded(parameters pdf.Value) bool {
	if parameters.Key("Predictor").IsNull() {
		return true
	}
	columns := parameters.Key("Columns").Int64()
	return columns >= 0 && columns <= maxPDFColumns
}

// decode decompresses stream data as the library will, reading its filter
// and decode parameters through resolve: no filter, or FlateDecode with no
// predictor or the PNG predictor 12. More than limit bytes, or predictor
// columns past maxPDFColumns, are past a bound; any other filter or predictor
// is refused.
func (c *pdfCheck) decode(header map[string]any, data []byte, limit int, resolve func(any) (any, error)) ([]byte, error) {
	filter, err := resolve(header["Filter"])
	if err != nil {
		return nil, err
	}
	parameters, err := resolve(header["DecodeParms"])
	if err != nil {
		return nil, err
	}
	// Each filter of an array takes the parameters at its own index.
	if items, isArray := filter.([]any); isArray {
		if len(items) > 1 {
			return nil, errPDFSyntax
		}
		list, _ := parameters.([]any)
		filter, parameters = nil, nil
		if len(items) == 1 {
			if filter, err = resolve(items[0]); err != nil {
				return nil, err
			}
		}
		if len(list) > 0 {
			if parameters, err = resolve(list[0]); err != nil {
				return nil, err
			}
		}
	}
	if filter == nil {
		if len(data) > limit {
			return nil, errPDFLimit
		}
		return data, nil
	}
	if filter != pdfName("FlateDecode") {
		return nil, errPDFSyntax
	}
	columns := 0
	if dictionary, ok := parameters.(map[string]any); ok {
		predictor, err := resolve(dictionary["Predictor"])
		if err != nil {
			return nil, err
		}
		if predictor != nil {
			// The library decodes predictor 12 and fails on any other.
			if predictor != int64(12) {
				return nil, errPDFSyntax
			}
			value, err := resolve(dictionary["Columns"])
			if err != nil {
				return nil, err
			}
			count, _ := value.(int64)
			if count <= 0 || count > maxPDFColumns {
				return nil, errPDFLimit
			}
			columns = int(count)
		}
	}
	reader, err := zlib.NewReader(bytes.NewReader(data))
	if err != nil {
		return nil, errPDFSyntax
	}
	defer reader.Close()
	decoded, err := io.ReadAll(io.LimitReader(reader, int64(limit)+1))
	if len(decoded) > limit {
		return nil, errPDFLimit
	}
	if err != nil {
		return nil, errPDFSyntax
	}
	if columns > 0 {
		return unpredict(decoded, columns)
	}
	return decoded, nil
}

// unpredict reverses the PNG predictors of rows of columns bytes, each led
// by its filter type.
func unpredict(data []byte, columns int) ([]byte, error) {
	if columns <= 0 || columns > maxPDFColumns {
		return nil, errPDFLimit
	}
	rowSize := columns + 1
	if len(data)%rowSize != 0 {
		return nil, errPDFSyntax
	}
	previous := make([]byte, columns)
	var out []byte
	for len(data) >= columns+1 {
		filter, row := data[0], bytes.Clone(data[1:columns+1])
		data = data[columns+1:]
		if filter > 4 {
			return nil, errPDFSyntax
		}
		for index := range row {
			left, up, upLeft := byte(0), previous[index], byte(0)
			if index > 0 {
				left, upLeft = row[index-1], previous[index-1]
			}
			switch filter {
			case 1:
				row[index] += left
			case 2:
				row[index] += up
			case 3:
				row[index] += byte((int(left) + int(up)) / 2)
			case 4:
				row[index] += paeth(left, up, upLeft)
			}
		}
		out = append(out, row...)
		previous = row
	}
	return out, nil
}

func paeth(left, up, upLeft byte) byte {
	estimate := int(left) + int(up) - int(upLeft)
	distanceLeft, distanceUp, distanceUpLeft := abs(estimate-int(left)), abs(estimate-int(up)), abs(estimate-int(upLeft))
	switch {
	case distanceLeft <= distanceUp && distanceLeft <= distanceUpLeft:
		return left
	case distanceUp <= distanceUpLeft:
		return up
	}
	return upLeft
}

func abs(value int) int {
	if value < 0 {
		return -value
	}
	return value
}
