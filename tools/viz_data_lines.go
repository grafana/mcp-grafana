package tools

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

var vizTextLimits = mustLoadTextLimits()

type textLimits struct{ dataLines, dataLineChars, valueChars, labels int }

func mustLoadTextLimits() textLimits {
	var constants map[string]struct {
		Value any `json:"value"`
	}
	mustReadVizRegistry("constants.json", &constants)
	get := func(name string, least float64) int {
		v, _ := constants[name].Value.(float64)
		if v < least {
			panic(fmt.Sprintf("constants.json: %s %v is too small", name, v))
		}
		return int(v)
	}
	return textLimits{
		dataLines:     get("maxDataLines", 1),
		dataLineChars: get("maxDataLineChars", 2),
		valueChars:    get("maxMessageValueChars", 2),
		labels:        get("maxMessageLabels", 1),
	}
}

// dataLinesFrame is the part of a frame that the data lines read (tool.55).
type dataLinesFrame struct {
	Schema struct {
		RefID *string `json:"refId"`
		Meta  struct {
			DataTopic string `json:"dataTopic"`
		} `json:"meta"`
		Fields []struct {
			Name   string          `json:"name"`
			Type   string          `json:"type"`
			Labels json.RawMessage `json:"labels"`
			Config struct {
				DisplayName       string `json:"displayName"`
				DisplayNameFromDS string `json:"displayNameFromDS"`
			} `json:"config"`
		} `json:"fields"`
	} `json:"schema"`
	Data struct {
		Values []json.RawMessage `json:"values"`
		Enums  []json.RawMessage `json:"enums"`
	} `json:"data"`
}

// vizDataLines gives the count line and the field lines of the frames (tool.53 to tool.58). The frames come in the
// order of the queries, then the other results in the code point order of their keys.
func vizDataLines(queryRefIDs []string, results map[string]vizResult, raw json.RawMessage) ([]string, error) {
	var decoded map[string]struct {
		Frames []dataLinesFrame `json:"frames"`
	}
	if err := json.Unmarshal(raw, &decoded); err != nil {
		return nil, fmt.Errorf("decode the frames for the data lines: %w", err)
	}
	keys := make([]string, 0, len(decoded))
	for key := range decoded {
		if !slices.Contains(queryRefIDs, key) {
			keys = append(keys, key)
		}
	}
	slices.Sort(keys)
	keys = append(slices.Clone(queryRefIDs), keys...)

	summary := vizSummary(results)
	lines := []string{fmt.Sprintf("Data: %d frames, %d number fields, %d rows.",
		summary["frameCount"], summary["fieldCountByType.number"], summary["rowCountTotal"])}
	fields, seen := 0, map[string]bool{}
	for _, key := range keys {
		if seen[key] {
			continue
		}
		seen[key] = true
		for _, f := range decoded[key].Frames {
			if f.Schema.Meta.DataTopic == "annotations" {
				continue
			}
			for i, field := range f.Schema.Fields {
				// As the summary counts it: an enum makes a field a string.
				if field.Type != "number" || (i < len(f.Data.Enums) && !isJSONNull(f.Data.Enums[i])) {
					continue
				}
				fields++
				if fields > vizTextLimits.dataLines {
					continue
				}
				var values json.RawMessage
				if i < len(f.Data.Values) {
					values = f.Data.Values[i]
				}
				refID := "null"
				if f.Schema.RefID != nil {
					refID = vizText(*f.Schema.RefID)
				}
				name := cmp.Or(field.Config.DisplayName, field.Config.DisplayNameFromDS, field.Name)
				labels, all := vizLabels(field.Labels)
				lines = append(lines, fieldLine(fieldNumbers(values), refID+" "+vizText(name), labels, all))
			}
		}
	}
	if left := fields - vizTextLimits.dataLines; left > 0 {
		lines = append(lines, fmt.Sprintf("… %d more not shown", left))
	}
	return lines, nil
}

// fieldNumbers gives the numbers part of a field line (tool.55, tool.56).
func fieldNumbers(values json.RawMessage) string {
	points, nulls := 0, 0
	lo, hi, last := math.Inf(1), math.Inf(-1), 0.0
	jsonArrayEach(values, func(elem []byte) bool {
		n, err := strconv.ParseFloat(string(elem), 64)
		// A number below the float64 range parses as 0 with ErrRange, as JSON.parse reads it; one above it is an
		// infinity, so it counts as a null.
		if err != nil && (!errors.Is(err, strconv.ErrRange) || math.IsInf(n, 0)) {
			nulls++ // null: a NaN or an infinity comes as null too
			return true
		}
		points++
		lo, hi, last = min(lo, n), max(hi, n), n
		return true
	})
	if points == 0 {
		return fmt.Sprintf("0 points, %d nulls", nulls)
	}
	return fmt.Sprintf("%d points, %d nulls, min %s, max %s, last %s", points, nulls, dataNumber(lo), dataNumber(hi), dataNumber(last))
}

// fieldLine joins the parts and keeps the line within maxDataLineChars: first it removes labels from the end, then
// it cuts the line (tool.58).
func fieldLine(numbers, names string, labels []string, all bool) string {
	for n := len(labels); ; n-- {
		text := "{" + strings.Join(labels[:n], ",")
		if n < len(labels) || !all {
			if n > 0 {
				text += ","
			}
			text += "…"
		}
		line := numbers + ": " + names + " " + text + "}"
		if utf8.RuneCountInString(line) <= vizTextLimits.dataLineChars {
			return line
		}
		if n == 0 {
			return cutRunes(line, vizTextLimits.dataLineChars)
		}
	}
}

// vizLabels gives the labels in the order of the response, as "key":"value" entries after the steps of state.23,
// and whether the entries have each label that is left after the steps.
func vizLabels(raw json.RawMessage) ([]string, bool) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	if tok, err := dec.Token(); err != nil || tok != json.Delim('{') {
		return nil, true
	}
	var entries []string
	keys := map[string]bool{}
	all := true
	for dec.More() {
		tok, err := dec.Token()
		if err != nil {
			break
		}
		var value string
		if err := dec.Decode(&value); err != nil {
			break
		}
		key := cleanText(tok.(string))
		if keys[key] {
			continue // a key equal to one before it gives no … (tool.58)
		}
		keys[key] = true
		if len(entries) == vizTextLimits.labels {
			all = false
			continue
		}
		entries = append(entries, jsonText(key)+":"+vizText(value))
	}
	return entries, all
}

// vizText does the four steps of state.23 on a value from the data source.
func vizText(s string) string { return jsonText(cleanText(s)) }

// cleanText does steps 1 to 3 of state.23.
func cleanText(s string) string {
	var kept []rune
	for _, r := range s {
		if hiddenRune(r) {
			continue
		}
		kept = append(kept, r)
	}
	joiner := func(r rune) bool { return r == 0x200C || r == 0x200D }
	var out []rune
	for i, r := range kept {
		if joiner(r) && (i == 0 || i == len(kept)-1 || joiner(kept[i-1]) || joiner(kept[i+1])) {
			continue
		}
		out = append(out, r)
	}
	return cutRunes(string(out), vizTextLimits.valueChars)
}

func hiddenRune(r rune) bool {
	switch {
	case r == 0x200C || r == 0x200D:
		return false
	case unicode.In(r, unicode.Cc, unicode.Cf, unicode.Zl, unicode.Zp):
		return true
	case r >= 0xFE00 && r <= 0xFE0F, r >= 0xE0100 && r <= 0xE01EF:
		return true
	}
	return r == 0x115F || r == 0x1160 || r == 0x2800 || r == 0x3164 || r == 0xFFA0
}

// cutRunes cuts s to n code points, with … as the last one.
func cutRunes(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n-1]) + "…"
}

// jsonText writes s as JSON.stringify does: no HTML escapes.
func jsonText(s string) string {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(s)
	return strings.TrimSuffix(b.String(), "\n")
}

// dataNumber gives a number with 4 significant digits at most, as JSON.stringify writes it (tool.56). It rounds the
// shortest decimal text, half away from zero.
func dataNumber(n float64) string {
	if n == 0 {
		return "0"
	}
	sign := ""
	if n < 0 {
		sign, n = "-", -n
	}
	// d.ddddde±x: the digits and the exponent of the first one.
	text := strconv.FormatFloat(n, 'e', -1, 64)
	mantissa, expText, _ := strings.Cut(text, "e")
	exp, _ := strconv.Atoi(expText)
	digits := []byte(strings.Replace(mantissa, ".", "", 1))
	if len(digits) > 4 {
		up := digits[4] >= '5'
		digits = digits[:4]
		for i := 3; up && i >= 0; i-- {
			if digits[i] == '9' {
				digits[i] = '0'
				continue
			}
			digits[i]++
			up = false
		}
		if up {
			digits = append([]byte{'1'}, digits[:3]...)
			exp++
		}
	}
	digits = bytes.TrimRight(digits, "0")
	if exp >= 21 || exp < -6 {
		out := string(digits[:1])
		if len(digits) > 1 {
			out += "." + string(digits[1:])
		}
		if exp >= 0 {
			return sign + out + "e+" + strconv.Itoa(exp)
		}
		return sign + out + "e" + strconv.Itoa(exp)
	}
	if exp < 0 {
		return sign + "0." + strings.Repeat("0", -exp-1) + string(digits)
	}
	if len(digits) <= exp+1 {
		return sign + string(digits) + strings.Repeat("0", exp+1-len(digits))
	}
	return sign + string(digits[:exp+1]) + "." + string(digits[exp+1:])
}
