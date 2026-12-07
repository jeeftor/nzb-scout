package nzb

import (
	"errors"
	"math"
	"strings"
)

// CheckArticles extracts the unique message IDs to check from a normalized NZB.
// Samples include every PAR2 index article and evenly cover the other articles.
func CheckArticles(data []byte, full bool, samplePct float64, sampleMin int) ([]string, error) {
	doc, err := parse(data)
	if err != nil {
		return nil, err
	}
	seen := make(map[string]bool)
	var mandatory, remaining []string
	for _, entry := range doc.Files {
		name := strings.ToLower(filename(entry.Subject))
		if !isPar2Index(name) {
			continue
		}
		for _, part := range entry.Segments {
			if !seen[part.ID] {
				mandatory = append(mandatory, part.ID)
				seen[part.ID] = true
			}
		}
	}
	for _, entry := range doc.Files {
		for _, part := range entry.Segments {
			if !seen[part.ID] {
				remaining = append(remaining, part.ID)
				seen[part.ID] = true
			}
		}
	}
	count := len(remaining)
	if !full {
		count = min(count, max(sampleMin, int(math.Ceil(samplePct*float64(count)/100))))
	}
	if len(mandatory)+count == 0 {
		return nil, errors.New("the sample did not select any articles")
	}
	if count == len(remaining) {
		return append(mandatory, remaining...), nil
	}
	for i := range count {
		// Take the middle of each equal-sized bucket, including a one-item sample.
		index := int(int64(2*i+1) * int64(len(remaining)) / int64(2*count))
		mandatory = append(mandatory, remaining[index])
	}
	return mandatory, nil
}

func isPar2Index(name string) bool {
	return strings.HasSuffix(name, ".par2") && !par2Volume.MatchString(name)
}
