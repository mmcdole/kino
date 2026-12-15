package search

import (
	"cmp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
)

// match carries the ranking and highlight positions for one title.
type match struct {
	index     int
	score     int
	runeLen   int
	positions []int // rune positions in the title for highlighting
}

type token struct {
	text  string
	runes []rune
	start int // rune offset in folded title
	end   int // exclusive rune offset
}

type preparedTitle struct {
	folded  string
	offsets []int
	runes   []rune
	tokens  []token
}

// fold makes Latin accents optional without removing marks from other scripts.
// Only titles with separate combining marks need a map back to original rune boundaries.
func fold(s string) ([]rune, []int) {
	runes := []rune(s)
	out := runes[:0]
	var offsets []int
	for i, r := range runes {
		if isLatinAccent(r, out) {
			if offsets == nil {
				offsets = appendRange(make([]int, 0, len(runes)+1), 0, i+1)
			}
			offsets[len(out)] = i + 1
			continue
		}
		if r >= utf8.RuneSelf && unicode.Is(unicode.Latin, r) {
			// A precomposed letter such as ō decomposes to its base followed by marks.
			r, _ = utf8.DecodeRuneInString(norm.NFD.String(string(r)))
		}
		out = append(out, unicode.ToLower(r))
		if offsets != nil {
			offsets = append(offsets, i+1)
		}
	}
	return out, offsets
}

func isLatinAccent(r rune, prefix []rune) bool {
	return r >= utf8.RuneSelf && unicode.Is(unicode.Mn, r) && unicode.Is(unicode.Diacritic, r) &&
		len(prefix) > 0 && unicode.Is(unicode.Latin, prefix[len(prefix)-1])
}

func prepareTitle(title string) preparedTitle {
	runes, offsets := fold(title)
	return preparedTitle{folded: string(runes), runes: runes, tokens: tokenizeRunes(runes), offsets: offsets}
}

// TitleMatch identifies a title and the sorted rune positions that matched.
type TitleMatch struct {
	Index          int
	MatchedIndexes []int
}

// MatchTitles returns matching titles, best match first.
func MatchTitles(query string, titles []string) []TitleMatch {
	q := prepareQuery(query)
	if len(q.tokens) == 0 {
		return nil
	}
	var matches []match
	for i, title := range titles {
		if m, ok := matchPrepared(prepareTitle(title), q, i); ok {
			matches = append(matches, m)
		}
	}
	slices.SortFunc(matches, compareMatches)
	results := make([]TitleMatch, len(matches))
	for i, m := range matches {
		results[i] = TitleMatch{Index: m.index, MatchedIndexes: m.positions}
	}
	return results
}

func compareMatches(a, b match) int {
	return cmp.Or(
		cmp.Compare(a.score, b.score),
		cmp.Compare(a.runeLen, b.runeLen),
		cmp.Compare(a.index, b.index),
	)
}

type preparedQuery struct {
	tokens []token
	subseq []rune // non-space query runes for subsequence fallback
}

func prepareQuery(query string) preparedQuery {
	runes, _ := fold(strings.TrimSpace(query))
	var subseq []rune
	for _, r := range runes {
		if !unicode.IsSpace(r) {
			subseq = append(subseq, r)
		}
	}
	return preparedQuery{
		tokens: tokenizeRunes(runes),
		subseq: subseq,
	}
}

func tokenizeRunes(runes []rune) []token {
	var tokens []token
	inWord := false
	wordStart := 0
	for i, r := range runes {
		isWord := unicode.IsLetter(r) || unicode.IsDigit(r)
		if isWord && !inWord {
			wordStart, inWord = i, true
		} else if !isWord && inWord {
			tok := runes[wordStart:i]
			tokens = append(tokens, token{text: string(tok), runes: tok, start: wordStart, end: i})
			inWord = false
		}
	}
	if inWord {
		tok := runes[wordStart:]
		tokens = append(tokens, token{text: string(tok), runes: tok, start: wordStart, end: len(runes)})
	}
	return tokens
}

// matchPrepared tries word-level AND matching (order-independent, typo-tolerant)
// and falls back to rune subsequence matching (e.g. "mrrbt" -> "Mr. Robot").
func matchPrepared(pt preparedTitle, q preparedQuery, index int) (match, bool) {
	idxs, score, ok := matchByTokens(pt, q.tokens)
	if !ok {
		idxs, score, ok = matchSubsequence(q.subseq, pt.runes)
	}
	if ok && pt.offsets != nil {
		var original []int
		for _, i := range idxs {
			original = appendRange(original, pt.offsets[i], pt.offsets[i+1])
		}
		idxs = original
	}
	return match{index: index, runeLen: len(pt.runes), score: score, positions: idxs}, ok
}

func matchByTokens(pt preparedTitle, queryTokens []token) ([]int, int, bool) {
	var usedStack [16]bool
	var used []bool
	if len(pt.tokens) <= len(usedStack) {
		used = usedStack[:len(pt.tokens)]
	} else {
		used = make([]bool, len(pt.tokens))
	}

	var matched []int
	totalScore := 0
	for _, qt := range queryTokens {
		bestScore, bestTok := -1, -1
		var bestIdxs []int

		for i, tt := range pt.tokens {
			if used[i] {
				continue
			}
			score, idxs := matchToken(qt, tt)
			if score >= 0 && (bestScore < 0 || score < bestScore) {
				bestScore, bestTok, bestIdxs = score, i, idxs
				if score == 0 {
					break
				}
			}
		}
		if bestScore < 0 {
			if idx := strings.Index(pt.folded, qt.text); idx >= 0 {
				runeStart := utf8.RuneCountInString(pt.folded[:idx])
				bestScore = 150 + runeStart
				bestIdxs = appendRange(nil, runeStart, runeStart+len(qt.runes))
			} else {
				return nil, 0, false
			}
		}
		if bestTok >= 0 {
			used[bestTok] = true
		}
		totalScore += bestScore
		matched = append(matched, bestIdxs...)
	}

	if extra := len(pt.tokens) - len(queryTokens); extra > 0 {
		totalScore += extra * 5
	}
	slices.Sort(matched)
	matched = slices.Compact(matched)
	return matched, totalScore, true
}

func matchToken(qt, tt token) (int, []int) {
	if qt.text == tt.text {
		return 0, appendRange(nil, tt.start, tt.end)
	}
	if strings.HasPrefix(tt.text, qt.text) {
		return 10, appendRange(nil, tt.start, tt.start+len(qt.runes))
	}
	if strings.HasPrefix(qt.text, tt.text) {
		return 20, appendRange(nil, tt.start, tt.end)
	}
	if idx := strings.Index(tt.text, qt.text); idx >= 0 {
		runeOffset := utf8.RuneCountInString(tt.text[:idx])
		start := tt.start + runeOffset
		return 50 + runeOffset, appendRange(nil, start, start+len(qt.runes))
	}
	maxTypos := allowedTypos(len(qt.runes))
	if maxTypos == 0 {
		return -1, nil
	}
	diff := len(qt.runes) - len(tt.runes)
	if diff < -maxTypos || diff > maxTypos {
		return -1, nil
	}
	dist := levenshteinDistance(qt.runes, tt.runes, maxTypos)
	if dist > maxTypos {
		return -1, nil
	}
	return 100 + dist*20, levenshteinPositions(qt.runes, tt.runes, tt.start)
}

func allowedTypos(length int) int {
	switch {
	case length <= 3:
		return 0
	case length <= 6:
		return 1
	default:
		return 2
	}
}

// levenshteinDistance computes edit distance with early exit when > limit,
// using stack storage for typical word lengths to avoid heap allocations.
func levenshteinDistance(a, b []rune, limit int) int {
	n, m := len(a), len(b)
	var prevBuf, currBuf [64]int
	var prev, curr []int
	if m+1 <= len(prevBuf) {
		prev, curr = prevBuf[:m+1], currBuf[:m+1]
	} else {
		prev, curr = make([]int, m+1), make([]int, m+1)
	}
	for j := 0; j <= m; j++ {
		prev[j] = j
	}
	for i := 1; i <= n; i++ {
		curr[0] = i
		rowMin := i
		for j := 1; j <= m; j++ {
			cost := 1
			if a[i-1] == b[j-1] {
				cost = 0
			}
			v := min(prev[j]+1, curr[j-1]+1, prev[j-1]+cost)
			curr[j] = v
			if v < rowMin {
				rowMin = v
			}
		}
		if rowMin > limit {
			return limit + 1
		}
		prev, curr = curr, prev
	}
	return prev[m]
}

// levenshteinPositions backtracks matched/substituted positions for highlighting
// (only called after levenshteinDistance confirms a match).
func levenshteinPositions(qRunes, tRunes []rune, titleOffset int) []int {
	qLen, tLen := len(qRunes), len(tRunes)
	cols := tLen + 1
	matrix := make([]int, (qLen+1)*cols)
	for i := 0; i <= qLen; i++ {
		matrix[i*cols] = i
	}
	for j := 0; j <= tLen; j++ {
		matrix[j] = j
	}
	for i := 1; i <= qLen; i++ {
		for j := 1; j <= tLen; j++ {
			cost := 1
			if qRunes[i-1] == tRunes[j-1] {
				cost = 0
			}
			matrix[i*cols+j] = min(
				matrix[(i-1)*cols+j]+1,
				matrix[i*cols+j-1]+1,
				matrix[(i-1)*cols+j-1]+cost,
			)
		}
	}

	matched := make([]int, 0, min(qLen, tLen))
	i, j := qLen, tLen
	for i > 0 && j > 0 {
		diag := matrix[(i-1)*cols+j-1]
		up := matrix[(i-1)*cols+j]
		left := matrix[i*cols+j-1]
		if qRunes[i-1] == tRunes[j-1] || (diag <= up && diag <= left) {
			matched = append(matched, titleOffset+j-1)
			i--
			j--
		} else if up < left {
			i--
		} else {
			j--
		}
	}
	slices.Reverse(matched)
	return matched
}

// matchSubsequence matches all query runes in order inside title runes.
func matchSubsequence(query, title []rune) ([]int, int, bool) {
	if len(query) == 0 || len(query) > len(title) {
		return nil, 0, false
	}
	var stack [32]int
	var idxs []int
	if len(query) <= len(stack) {
		idxs = stack[:0]
	} else {
		idxs = make([]int, 0, len(query))
	}
	qi := 0
	for ti, r := range title {
		if r == query[qi] {
			idxs = append(idxs, ti)
			qi++
			if qi == len(query) {
				out := slices.Clone(idxs)
				spread := out[len(out)-1] - out[0] + 1 - len(query)
				return out, 250 + spread + out[0], true
			}
		}
	}
	return nil, 0, false
}

func appendRange(dst []int, start, end int) []int {
	for i := start; i < end; i++ {
		dst = append(dst, i)
	}
	return dst
}
