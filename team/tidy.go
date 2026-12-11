package team

import (
	"bytes"
	"fmt"
	"os"
	"reflect"

	"gopkg.in/yaml.v3"
)

// Tidy rewrites the team file in mandos's own form: the standard "Managed by mandos"
// header and no other comments (left-overs from hand edits and the wpsite era). It
// never changes data: the result is checked to parse to exactly the same values, or
// nothing is written. Returns the file before and after (equal = nothing to do).
func Tidy(path string, dryRun bool) (before, after string, err error) {
	b, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return "", "", fmt.Errorf("team file not found at %s — is your Google Drive mounted?", path)
		}
		return "", "", err
	}
	out, err := tidyBytes(b)
	if err != nil {
		return "", "", err
	}
	before, after = string(b), string(out)
	if before == after || dryRun {
		return before, after, nil
	}
	err = editDoc(path, func(doc *yaml.Node) error { stripComments(doc); return nil })
	if err != nil {
		return before, after, err
	}
	// editTop re-reads the file; make sure what landed is what was shown.
	now, err := os.ReadFile(path)
	if err == nil && string(now) != after {
		err = fmt.Errorf("the team file was written but differs from the preview — please check it")
	}
	return before, after, err
}

func tidyBytes(b []byte) ([]byte, error) {
	var doc yaml.Node
	if err := yaml.Unmarshal(b, &doc); err != nil {
		return nil, fmt.Errorf("parsing the team file: %w", err)
	}
	if len(doc.Content) == 0 {
		return nil, fmt.Errorf("the team file is empty")
	}
	stripComments(&doc)
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(&doc); err != nil {
		return nil, err
	}
	if err := enc.Close(); err != nil {
		return nil, err
	}
	out := withManagedHeader(buf.Bytes())
	var was, now any
	if err := yaml.Unmarshal(b, &was); err != nil {
		return nil, err
	}
	if err := yaml.Unmarshal(out, &now); err != nil {
		return nil, err
	}
	if !reflect.DeepEqual(was, now) {
		return nil, fmt.Errorf("tidying would change data — refusing (this is a bug, nothing was written)")
	}
	return out, nil
}

func stripComments(n *yaml.Node) {
	n.HeadComment, n.LineComment, n.FootComment = "", "", ""
	for _, c := range n.Content {
		stripComments(c)
	}
}
