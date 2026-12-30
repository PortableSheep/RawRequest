package templating

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"math/big"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var dynamicPattern = regexp.MustCompile(`\{\{\s*\$([A-Za-z][\w.]*)([^}\r\n]*)\}\}`)

// ResolveDynamic replaces generated placeholders such as {{$uuid}} and
// {{$randomInt 1 10}}. Each occurrence gets its own value. Unknown names are
// left as written.
func ResolveDynamic(input string) string {
	if !strings.Contains(input, "{{") {
		return input
	}
	return dynamicPattern.ReplaceAllStringFunc(input, func(match string) string {
		m := dynamicPattern.FindStringSubmatch(match)
		if v, ok := dynamicValue(m[1], strings.Fields(m[2])); ok {
			return v
		}
		return match
	})
}

func dynamicValue(name string, args []string) (string, bool) {
	now := time.Now()
	switch name {
	case "uuid", "guid", "randomUUID", "random.uuid":
		return newUUID(), true
	case "timestamp":
		return strconv.FormatInt(offsetTime(now, args).Unix(), 10), true
	case "timestampMs":
		return strconv.FormatInt(offsetTime(now, args).UnixMilli(), 10), true
	case "isoTimestamp":
		return offsetTime(now, args).UTC().Format("2006-01-02T15:04:05.000Z"), true
	case "datetime":
		format := time.RFC3339
		if len(args) > 0 {
			switch strings.ToLower(args[0]) {
			case "rfc1123":
				format = http.TimeFormat
			case "date":
				format = "2006-01-02"
			case "iso8601":
			default:
				return "", false
			}
			args = args[1:]
		}
		return offsetTime(now, args).UTC().Format(format), true
	case "randomInt", "random.integer":
		lo, hi := 0, 1000
		if len(args) == 2 {
			a, errA := strconv.Atoi(args[0])
			b, errB := strconv.Atoi(args[1])
			if errA != nil || errB != nil {
				return "", false
			}
			lo, hi = a, b
		}
		if hi <= lo {
			return "", false
		}
		return strconv.Itoa(lo + randomBelow(hi-lo)), true
	case "randomBoolean":
		return strconv.FormatBool(randomBelow(2) == 1), true
	case "randomString", "random.alphanumeric":
		n := 16
		if len(args) == 1 {
			v, err := strconv.Atoi(args[0])
			if err != nil || v < 1 || v > 4096 {
				return "", false
			}
			n = v
		}
		return randomString(n), true
	case "randomEmail", "random.email":
		return strings.ToLower(randomString(10)) + "@example.com", true
	case "randomFirstName":
		return pick("Ada", "Alan", "Grace", "Linus", "Margaret", "Dennis", "Barbara", "Ken"), true
	case "randomLastName":
		return pick("Lovelace", "Turing", "Hopper", "Hamilton", "Ritchie", "Liskov", "Thompson"), true
	}
	return "", false
}

// offsetTime applies a trailing "<amount> <unit>" such as "-1 d".
func offsetTime(t time.Time, args []string) time.Time {
	if len(args) != 2 {
		return t
	}
	n, err := strconv.Atoi(args[0])
	if err != nil {
		return t
	}
	switch args[1] {
	case "s":
		return t.Add(time.Duration(n) * time.Second)
	case "m":
		return t.Add(time.Duration(n) * time.Minute)
	case "h":
		return t.Add(time.Duration(n) * time.Hour)
	case "d":
		return t.AddDate(0, 0, n)
	case "w":
		return t.AddDate(0, 0, 7*n)
	case "M":
		return t.AddDate(0, n, 0)
	case "y":
		return t.AddDate(n, 0, 0)
	}
	return t
}

func newUUID() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	h := hex.EncodeToString(b)
	return fmt.Sprintf("%s-%s-%s-%s-%s", h[:8], h[8:12], h[12:16], h[16:20], h[20:])
}

func randomBelow(n int) int {
	v, err := rand.Int(rand.Reader, big.NewInt(int64(n)))
	if err != nil {
		return 0
	}
	return int(v.Int64())
}

func randomString(n int) string {
	const alphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789"
	b := make([]byte, n)
	for i := range b {
		b[i] = alphabet[randomBelow(len(alphabet))]
	}
	return string(b)
}

func pick(options ...string) string { return options[randomBelow(len(options))] }

var unresolvedPattern = regexp.MustCompile(`\{\{\s*([^{}\r\n]+?)\s*\}\}`)

// Unresolved lists the distinct placeholders still present in the inputs.
func Unresolved(inputs ...string) []string {
	var out []string
	seen := map[string]bool{}
	for _, in := range inputs {
		for _, m := range unresolvedPattern.FindAllStringSubmatch(in, -1) {
			if !seen[m[1]] {
				seen[m[1]] = true
				out = append(out, m[1])
			}
		}
	}
	return out
}
