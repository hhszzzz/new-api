package modellab

import (
	"bytes"
	"encoding/xml"
	"errors"
	"io"
	"regexp"
	"strings"

	"github.com/QuantumNous/new-api/model"
)

var (
	svgBlockRegex      = regexp.MustCompile(`(?is)<svg\b[^>]*>.*?</svg>`)
	unsafeCSSURLRegex  = regexp.MustCompile(`(?i)(@import\b|expression\s*\(|javascript:|url\s*\(\s*['"]?\s*(?:https?:|//|data:|javascript:))`)
	svgBlockedElements = map[string]struct{}{
		"script":        {},
		"foreignobject": {},
		"iframe":        {},
		"object":        {},
		"embed":         {},
		"applet":        {},
		"meta":          {},
		"link":          {},
		"base":          {},
		"audio":         {},
		"video":         {},
	}
	svgPrimitiveTags = map[string]struct{}{
		"path":     {},
		"circle":   {},
		"ellipse":  {},
		"rect":     {},
		"polygon":  {},
		"polyline": {},
		"line":     {},
		"text":     {},
	}
)

// SanitizedSVG holds a sanitized SVG document and deterministic structural stats.
type SanitizedSVG struct {
	SVG             string         `json:"svg"`
	HasViewBox      bool           `json:"has_view_box"`
	ElementCount    int            `json:"element_count"`
	PrimitiveCount  int            `json:"primitive_count"`
	DistinctTags    int            `json:"distinct_tags"`
	StrippedItems   int            `json:"stripped_items"`
	StructuralScore float64        `json:"structural_score"`
	TagCounts       map[string]int `json:"tag_counts,omitempty"`
}

// ExtractAndSanitizeSVG locates the richest valid <svg>...</svg> block in raw model output,
// parses and re-serializes it using encoding/xml while removing scripts, event handlers,
// foreignObject, and external URLs.
func ExtractAndSanitizeSVG(raw string) (*SanitizedSVG, error) {
	matches := svgBlockRegex.FindAllString(raw, 8)
	if len(matches) == 0 {
		return nil, errors.New("no <svg> block found in model output")
	}
	var (
		best    *SanitizedSVG
		lastErr error
	)
	for _, candidate := range matches {
		res, err := sanitizeSVGBlock(candidate)
		if err != nil {
			lastErr = err
			continue
		}
		if best == nil || res.StructuralScore > best.StructuralScore || (res.StructuralScore == best.StructuralScore && res.PrimitiveCount > best.PrimitiveCount) {
			best = res
		}
	}
	if best != nil {
		return best, nil
	}
	if lastErr != nil {
		return nil, lastErr
	}
	return nil, errors.New("invalid svg xml syntax")
}

func sanitizeSVGBlock(match string) (*SanitizedSVG, error) {
	if len(match) > model.ModelLabMaxArtifactBytes {
		return nil, errors.New("svg exceeds maximum allowed size")
	}

	decoder := xml.NewDecoder(strings.NewReader(match))
	decoder.Strict = false
	decoder.AutoClose = xml.HTMLAutoClose

	var out bytes.Buffer
	encoder := xml.NewEncoder(&out)

	tagCounts := map[string]int{}
	hasViewBox := false
	elementCount := 0
	primitiveCount := 0
	strippedItems := 0
	skipDepth := 0
	inStyle := false
	rootSeen := false

	for {
		tok, err := decoder.Token()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, errors.New("invalid svg xml syntax")
		}

		switch t := tok.(type) {
		case xml.StartElement:
			local := strings.ToLower(strings.TrimSpace(t.Name.Local))
			if skipDepth > 0 {
				skipDepth++
				strippedItems++
				continue
			}
			if _, blocked := svgBlockedElements[local]; blocked {
				skipDepth = 1
				strippedItems++
				continue
			}
			if !rootSeen {
				if local != "svg" {
					continue
				}
				rootSeen = true
			}

			cleaned := xml.StartElement{Name: xml.Name{Local: t.Name.Local}}
			for _, attr := range t.Attr {
				attrLocal := strings.ToLower(strings.TrimSpace(attr.Name.Local))
				attrPrefix := strings.ToLower(strings.TrimSpace(attr.Name.Space))
				// Namespace declarations are normalized below. In particular, keeping
				// xmlns:xlink while dropping or rewriting its namespace can produce
				// malformed XML or duplicate xmlns attributes.
				if attrPrefix == "xmlns" || attrLocal == "xmlns" {
					continue
				}
				if attrLocal == "" || strings.HasPrefix(attrLocal, "on") {
					strippedItems++
					continue
				}
				if isURLBearingAttr(attrLocal) && !isSafeSVGURL(attr.Value) {
					strippedItems++
					continue
				}
				if attrLocal == "style" && unsafeCSSURLRegex.MatchString(attr.Value) {
					strippedItems++
					continue
				}
				if local == "svg" && attrLocal == "viewbox" && strings.TrimSpace(attr.Value) != "" {
					hasViewBox = true
				}
				name := xml.Name{Local: attr.Name.Local}
				if attrPrefix == "http://www.w3.org/1999/xlink" && attrLocal == "href" {
					// SVG 2 uses plain href. Keep only the safe internal fragment
					// form accepted above, and avoid emitting an undeclared prefix.
					name = xml.Name{Local: "href"}
				} else if attrPrefix != "" {
					strippedItems++
					continue
				}
				cleaned.Attr = append(cleaned.Attr, xml.Attr{Name: name, Value: attr.Value})
			}
			if local == "svg" {
				cleaned.Attr = append(cleaned.Attr, xml.Attr{
					Name:  xml.Name{Local: "xmlns"},
					Value: "http://www.w3.org/2000/svg",
				})
			}
			if err := encoder.EncodeToken(cleaned); err != nil {
				return nil, err
			}
			elementCount++
			tagCounts[local]++
			if _, isPrim := svgPrimitiveTags[local]; isPrim {
				primitiveCount++
			}
			if local == "style" {
				inStyle = true
			}

		case xml.EndElement:
			local := strings.ToLower(strings.TrimSpace(t.Name.Local))
			if skipDepth > 0 {
				skipDepth--
				continue
			}
			if !rootSeen {
				continue
			}
			if local == "style" {
				inStyle = false
			}
			if err := encoder.EncodeToken(xml.EndElement{Name: xml.Name{Local: t.Name.Local}}); err != nil {
				return nil, err
			}

		case xml.CharData:
			if skipDepth > 0 || !rootSeen {
				continue
			}
			if inStyle && unsafeCSSURLRegex.Match(t) {
				strippedItems++
				continue
			}
			if err := encoder.EncodeToken(t.Copy()); err != nil {
				return nil, err
			}
		}
	}

	if err := encoder.Flush(); err != nil {
		return nil, err
	}
	sanitized := strings.TrimSpace(out.String())
	if !rootSeen || sanitized == "" || elementCount < 2 {
		return nil, errors.New("svg contains no drawable elements")
	}
	if len(sanitized) > model.ModelLabMaxArtifactBytes {
		return nil, errors.New("sanitized svg exceeds maximum allowed size")
	}

	score := computeSVGStructuralScore(hasViewBox, primitiveCount, len(tagCounts))
	return &SanitizedSVG{
		SVG:             sanitized,
		HasViewBox:      hasViewBox,
		ElementCount:    elementCount,
		PrimitiveCount:  primitiveCount,
		DistinctTags:    len(tagCounts),
		StrippedItems:   strippedItems,
		StructuralScore: score,
		TagCounts:       tagCounts,
	}, nil
}

func isURLBearingAttr(attrLocal string) bool {
	switch attrLocal {
	case "href", "src", "action", "formaction", "poster", "background", "data":
		return true
	default:
		return false
	}
}

func isSafeSVGURL(raw string) bool {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return true
	}
	// Only permit internal SVG fragment references like #grad1.
	return strings.HasPrefix(trimmed, "#")
}

func computeSVGStructuralScore(hasViewBox bool, primitiveCount int, distinctTags int) float64 {
	score := 25.0 // valid parseable XML root <svg>
	if hasViewBox {
		score += 15.0
	}
	// Up to 40 points for rich geometric primitives (saturates at 20 primitives).
	primRatio := min(float64(primitiveCount)/20.0, 1.0)
	score += primRatio * 40.0
	// Up to 20 points for tag diversity (e.g. path, circle, ellipse, g, polygon).
	tagRatio := min(float64(distinctTags)/6.0, 1.0)
	score += tagRatio * 20.0
	return float64(int(score*10+0.5)) / 10.0
}
