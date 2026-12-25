package pluginkit

import "strconv"

// RegexWindow returns a conservative upper bound, in UTF-16 code units, on how
// much text a regular expression match can depend on, for deciding matches in
// a bounded streaming window. finite is false for patterns whose matches are
// unbounded or cannot be bounded conservatively (repetition without a finite
// upper bound, backreferences, whole-stream anchors, negative lookaheads and
// lookbehinds, and malformed groups).
//
// The analysis covers the regular-expression syntax JavaScript accepts in the
// subset plugins need for streamed reply checks. It never runs the pattern; it
// only walks its source.
func RegexWindow(pattern string) (window int, finite bool) {
	p := regexWindowParser{pattern: []rune(pattern), finite: true}
	width := p.expression(false)
	if !p.finite || p.index != len(p.pattern) {
		return regexWindowOverflow, false
	}
	return width, true
}

const (
	regexWindowOverflow = maxReplyHold + 1
	// regexWindowMaxDepth bounds group recursion so a deeply nested pattern
	// cannot exhaust the stack.
	regexWindowMaxDepth = 256
)

type regexWindowParser struct {
	pattern []rune
	index   int
	depth   int
	finite  bool
}

func (p *regexWindowParser) unbounded() int {
	p.finite = false
	return regexWindowOverflow
}

func (p *regexWindowParser) add(left, right int) int {
	if left >= regexWindowOverflow-right {
		return regexWindowOverflow
	}
	return left + right
}

func (p *regexWindowParser) multiply(width, count int) int {
	if width == 0 || count == 0 {
		return 0
	}
	if width > regexWindowOverflow/count {
		return regexWindowOverflow
	}
	return min(regexWindowOverflow, width*count)
}

func (p *regexWindowParser) peek(offset int) rune {
	if p.index+offset >= len(p.pattern) {
		return 0
	}
	return p.pattern[p.index+offset]
}

func (p *regexWindowParser) characterClassWidth() int {
	// The opening bracket was consumed by atomWidth.
	for p.index < len(p.pattern) {
		character := p.pattern[p.index]
		p.index++
		if character == '\\' {
			if p.index < len(p.pattern) {
				p.index++
			}
			continue
		}
		if character == ']' {
			return 1
		}
	}
	return p.unbounded()
}

func (p *regexWindowParser) groupExpression() int {
	if p.depth >= regexWindowMaxDepth {
		return p.unbounded()
	}
	p.depth++
	width := p.expression(true)
	p.depth--
	return width
}

func (p *regexWindowParser) atomWidth() int {
	if p.index >= len(p.pattern) {
		return p.unbounded()
	}
	character := p.pattern[p.index]
	p.index++
	if character == '[' {
		return p.characterClassWidth()
	}
	if character == '\\' {
		if p.index >= len(p.pattern) {
			return p.unbounded()
		}
		escaped := p.pattern[p.index]
		p.index++
		if (escaped >= '1' && escaped <= '9') || escaped == 'k' {
			return p.unbounded()
		}
		switch escaped {
		case 'x':
			p.index += 2
		case 'u':
			if p.peek(0) == '{' {
				return p.unbounded()
			}
			p.index += 4
		case 'c':
			p.index++
		case 'p', 'P':
			if p.peek(0) == '{' {
				end := -1
				for offset := 1; p.index+offset < len(p.pattern); offset++ {
					if p.pattern[p.index+offset] == '}' {
						end = p.index + offset
						break
					}
				}
				if end < 0 {
					return p.unbounded()
				}
				p.index = end + 1
				// A Unicode property may match a code point outside the BMP.
				return 2
			}
		}
		// An assertion or a class-like escape consumes no text in most
		// positions, but it may depend on a neighboring code unit to decide;
		// count one so the rolling window keeps that neighbor.
		return 1
	}
	// Whole-stream anchors cannot be decided inside a bounded rolling window.
	if character == '^' || character == '$' {
		return p.unbounded()
	}
	if character == ')' {
		return p.unbounded()
	}
	if character != '(' {
		if character > 0xFFFF {
			return 2
		}
		return 1
	}

	if p.peek(0) == '?' {
		p.index++
		groupType := p.peek(0)
		switch groupType {
		case ':', '=':
			p.index++
		case '!':
			p.index++
			p.groupExpression()
			if p.peek(0) == ')' {
				p.index++
			}
			return p.unbounded()
		case '<':
			next := p.peek(1)
			switch next {
			case '=':
				p.index += 2
			case '!':
				p.index += 2
				p.groupExpression()
				if p.peek(0) == ')' {
					p.index++
				}
				return p.unbounded()
			default:
				end := -1
				for offset := 1; p.index+offset < len(p.pattern); offset++ {
					if p.pattern[p.index+offset] == '>' {
						end = p.index + offset
						break
					}
				}
				if end < 0 {
					return p.unbounded()
				}
				p.index = end + 1
			}
		default:
			return p.unbounded()
		}
	}

	width := p.groupExpression()
	if p.peek(0) != ')' {
		return p.unbounded()
	}
	p.index++
	return width
}

func (p *regexWindowParser) quantifiedWidth(width int) int {
	if p.index >= len(p.pattern) {
		return width
	}
	character := p.pattern[p.index]
	if character == '*' || character == '+' {
		p.index++
		if p.peek(0) == '?' {
			p.index++
		}
		return p.unbounded()
	}
	if character == '?' {
		p.index++
		if p.peek(0) == '?' {
			p.index++
		}
		return width
	}
	if character != '{' {
		return width
	}
	end := -1
	for offset := 1; p.index+offset < len(p.pattern); offset++ {
		if p.pattern[p.index+offset] == '}' {
			end = p.index + offset
			break
		}
	}
	if end < 0 {
		return width
	}
	quantifier := string(p.pattern[p.index+1 : end])
	minimum, maximum, hasComma, ok := parseQuantifierBounds(quantifier)
	if !ok {
		return width
	}
	if hasComma && maximum < 0 {
		p.index = end + 1
		if p.peek(0) == '?' {
			p.index++
		}
		return p.unbounded()
	}
	if maximum < 0 {
		maximum = minimum
	}
	p.index = end + 1
	if p.peek(0) == '?' {
		p.index++
	}
	return p.multiply(width, maximum)
}

// parseQuantifierBounds reads {n}, {n,} and {n,m}; an empty maximum means
// infinity (-1).
func parseQuantifierBounds(quantifier string) (minimum, maximum int, hasComma, ok bool) {
	if quantifier == "" {
		return 0, 0, false, false
	}
	for _, character := range quantifier {
		if (character < '0' || character > '9') && character != ',' {
			return 0, 0, false, false
		}
	}
	first, second, comma := quantifier, "", false
	for index := range len(quantifier) {
		if quantifier[index] == ',' {
			first, second, comma = quantifier[:index], quantifier[index+1:], true
			break
		}
	}
	if first == "" {
		return 0, 0, comma, false
	}
	value, err := strconv.Atoi(first)
	if err != nil || value < 0 {
		return 0, 0, comma, false
	}
	minimum = value
	if !comma {
		return minimum, minimum, false, true
	}
	if second == "" {
		return minimum, -1, true, true
	}
	upper, err := strconv.Atoi(second)
	if err != nil || upper < 0 {
		return 0, 0, true, false
	}
	return minimum, upper, true, true
}

func (p *regexWindowParser) expression(stopAtGroup bool) int {
	branch := 0
	longest := 0
	for p.index < len(p.pattern) {
		character := p.pattern[p.index]
		if character == ')' && stopAtGroup {
			break
		}
		if character == '|' {
			longest = max(longest, branch)
			branch = 0
			p.index++
			continue
		}
		atom := p.atomWidth()
		branch = p.add(branch, p.quantifiedWidth(atom))
	}
	return max(longest, branch)
}
