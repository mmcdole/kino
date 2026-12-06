package search

import (
	"cmp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Match is one title matched by MatchTitles, ordered best-first (lower Score is better).
type Match struct {
	Index          int
	Score          int
	MatchedIndexes []int // rune positions in the title for highlighting
}

type token struct {
	text  string
	runes []rune
	start int // rune offset in original title
	end   int // exclusive rune offset
}

type preparedTitle struct {
	lower  string
	runes  []rune
	tokens []token
}

func prepareTitle(title string) preparedTitle {
	lower := strings.ToLower(title)
	runes := []rune(lower)
	return preparedTitle{
		lower:  lower,
		runes:  runes,
		tokens: tokenizeRunes(runes),
	}
}

// MatchTitles matches query against raw titles (e.g., in-column filtering),
// returning results sorted best-first.
func MatchTitles(query string, titles []string) []Match {
	q := prepareQuery(query)
	if len(q.tokens) == 0 {
		return nil
	}
	var matches []Match
	for i, title := range titles {
		if m, ok := matchPrepared(prepareTitle(title), q, i); ok {
			matches = append(matches, m)
		}
	}
	sortMatches(matches, func(i int) int { return len(titles[i]) })
	return matches
}

// matchPreparedTitles matches query against pre-tokenized titles (used by Index).
func matchPreparedTitles(query string, titles []preparedTitle) []Match {
	q := prepareQuery(query)
	if len(q.tokens) == 0 {
		return nil
	}
	var matches []Match
	for i := range titles {
		if m, ok := matchPrepared(titles[i], q, i); ok {
			matches = append(matches, m)
		}
	}
	sortMatches(matches, func(i int) int { return len(titles[i].runes) })
	return matches
}

type preparedQuery struct {
	tokens   []token
	subseq   []rune // non-space query runes for subsequence fallback
}

func prepareQuery(query string) preparedQuery {
	query = strings.TrimSpace(strings.ToLower(query))
	if query == "" {
		return preparedQuery{}
	}
	runes := []rune(query)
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
func matchPrepared(pt preparedTitle, q preparedQuery, index int) (Match, bool) {
	if m, ok := matchByTokens(pt, q.tokens, index); ok {
		return m, true
	}
	if idxs, score, ok := matchSubsequence(q.subseq, pt.runes); ok {
		return Match{Index: index, Score: score, MatchedIndexes: idxs}, true
	}
	return Match{}, false
}

func matchByTokens(pt preparedTitle, queryTokens []token, index int) (Match, bool) {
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
			if idx := strings.Index(pt.lower, qt.text); idx >= 0 {
				runeStart := utf8.RuneCountInString(pt.lower[:idx])
				bestScore = 150 + runeStart
				bestIdxs = appendRange(nil, runeStart, runeStart+len(qt.runes))
			} else {
				return Match{}, false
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
	return Match{Index: index, Score: totalScore, MatchedIndexes: matched}, true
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

func sortMatches(matches []Match, titleLen func(int) int) {
	slices.SortFunc(matches, func(a, b Match) int {
		return cmp.Or(
			cmp.Compare(a.Score, b.Score),
			cmp.Compare(titleLen(a.Index), titleLen(b.Index)),
			cmp.Compare(a.Index, b.Index),
		)
	})
}
