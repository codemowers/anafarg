package catalog

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// maxHelpTitle bounds a HELP-derived title; longer first sentences are
// explanations rather than names.
const maxHelpTitle = 56

var (
	// Stability tags and deprecation notes Kubernetes components prepend.
	helpTag = regexp.MustCompile(`^(\[[^\]]*\]|\((?i:deprecated)[^)]*\))\s*`)
	// Counting boilerplate: the chart already shows a count or rate.
	helpOpening = regexp.MustCompile(`^(?i:(the )?(total |cumulative )?(number|count) of |the |a )`)
	// Units belong on the axis: "in seconds" or a whole "(in bytes)".
	helpUnit = regexp.MustCompile(`(?i),?\s+in\s+(nano|micro|milli)?(seconds|bytes|bits|percent)\b|\s*\((in\s+)?(nano|micro|milli)?(seconds|bytes|bits|percent)\)`)
	// Raw identifiers and procfs or netstat field dumps restate the metric name.
	helpRaw = regexp.MustCompile(`_|(?i)information field|^(?i:statistic )|^/|:$`)
)

var helpAbbreviations = map[string]bool{"e.g": true, "i.e": true, "etc": true, "vs": true, "approx": true, "cf": true}

// CleanHelp removes leading stability tags and deprecation notes and
// collapses whitespace.
func CleanHelp(help string) string {
	s := strings.Join(strings.Fields(help), " ")
	for {
		trimmed := helpTag.ReplaceAllString(s, "")
		if trimmed == s {
			return s
		}
		s = trimmed
	}
}

// HelpTitle derives a chart title from Prometheus HELP: its first sentence
// with tags, counting boilerplate and a trailing unit removed. rest is the
// HELP after that sentence. ok is false when the sentence is too long, empty
// or only restates the metric name; callers then keep the name-based title.
func HelpTitle(help string) (title, rest string, ok bool) {
	first, rest := firstSentence(CleanHelp(help))
	title = strings.TrimRight(first, ".!? ")
	title = helpOpening.ReplaceAllString(title, "")
	title = helpUnit.ReplaceAllString(title, "")
	title = strings.TrimSpace(title)
	n := utf8.RuneCountInString(title)
	if n < 4 || n > maxHelpTitle || helpRaw.MatchString(title) {
		return "", "", false
	}
	return capitalize(title), capitalize(rest), true
}

// firstSentence splits at the first sentence end: ., ! or ? followed by a
// space and an uppercase letter or parenthesis, or "; ". A period without a
// following space (runtime.AddCleanup, 1.34.0, Node.js) or after a common
// abbreviation (i.e.) does not end a sentence.
func firstSentence(s string) (string, string) {
	for i := 0; i < len(s)-1; i++ {
		c := s[i]
		if s[i+1] != ' ' {
			continue
		}
		if c == ';' {
			return s[:i], strings.TrimSpace(s[i+1:])
		}
		if c != '.' && c != '!' && c != '?' {
			continue
		}
		next, _ := utf8.DecodeRuneInString(strings.TrimLeft(s[i+1:], " "))
		if !unicode.IsUpper(next) && next != '(' {
			continue
		}
		if c == '.' {
			word := s[:i]
			if j := strings.LastIndexAny(word, " ("); j >= 0 {
				word = word[j+1:]
			}
			if helpAbbreviations[strings.ToLower(word)] {
				continue
			}
		}
		return s[:i+1], strings.TrimSpace(s[i+1:])
	}
	return s, ""
}

func capitalize(s string) string {
	r, n := utf8.DecodeRuneInString(s)
	if n == 0 {
		return s
	}
	return string(unicode.ToUpper(r)) + s[n:]
}

// dedupeHelpTitles reverts HELP-derived titles that different metric
// families of one source share, such as kube-state-metrics' "Unix creation
// timestamp", to their name-based titles so cards stay distinguishable.
func dedupeHelpTitles(jobs map[string]map[string]*Family) {
	names := map[string]map[string]bool{}
	for _, fams := range jobs {
		for _, f := range fams {
			if f.helpTitle {
				if names[f.Title] == nil {
					names[f.Title] = map[string]bool{}
				}
				names[f.Title][f.Name] = true
			}
		}
	}
	for _, fams := range jobs {
		for _, f := range fams {
			if f.helpTitle && len(names[f.Title]) > 1 {
				f.Title, f.Detail, f.helpTitle = HumanTitle(f.Name, f.Unit), CleanHelp(f.Help), false
			}
		}
	}
}
