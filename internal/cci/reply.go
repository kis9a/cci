package cci

import (
	"bufio"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"strings"
)

// defaultMaxLineSize is used when Config.MaxLineSizeBytes is unset, matching
// CloneJSONL's fallback.
const defaultMaxLineSize = 10 * 1024 * 1024

// ReplyStats reports lines that ExtractAssistantTexts could not use.
type ReplyStats struct {
	ParseErrors int // lines that were not valid JSON
	Oversized   int // lines longer than the max line size
}

// replyLine is the subset of a JSONL record that reply needs. content is kept
// raw because it is a string for plain prompts and an array for structured
// messages; only the array form carries assistant text blocks.
type replyLine struct {
	Type    string `json:"type"`
	Message struct {
		Content json.RawMessage `json:"content"`
	} `json:"message"`
}

type replyBlock struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

// ExtractAssistantTexts returns, in log order, the text of every assistant
// message in a Claude Code JSONL log: for each line with type "assistant" whose
// message.content is an array, the text of its "text" blocks concatenated.
// Messages whose text is blank (tool calls only, thinking only) are omitted.
//
// Lines that are not valid JSON are skipped, and so are lines longer than
// maxLineSize, which are drained without being buffered so a huge tool result
// cannot exhaust memory. Only an I/O error is returned as an error.
func ExtractAssistantTexts(r io.Reader, maxLineSize int) ([]string, ReplyStats, error) {
	if maxLineSize <= 0 {
		maxLineSize = defaultMaxLineSize
	}
	var stats ReplyStats
	var texts []string
	reader := bufio.NewReaderSize(r, 64*1024)
	for {
		line, oversized, err := readLineSkipping(reader, maxLineSize)
		if oversized {
			stats.Oversized++
		} else if text, ok, parseErr := assistantText(line); parseErr != nil {
			stats.ParseErrors++
		} else if ok {
			texts = append(texts, text)
		}
		if err == io.EOF {
			return texts, stats, nil
		}
		if err != nil {
			return texts, stats, err
		}
	}
}

// readLineSkipping reads one line like readLine, but instead of failing on a
// line longer than maxSize it discards the rest of that line and reports
// oversized, so the caller can carry on with the next line.
func readLineSkipping(reader *bufio.Reader, maxSize int) (line []byte, oversized bool, err error) {
	for {
		chunk, err := reader.ReadSlice('\n')
		if !oversized {
			if len(line)+len(chunk) > maxSize {
				oversized = true
				line = nil
			} else {
				line = append(line, chunk...)
			}
		}
		if err == bufio.ErrBufferFull {
			continue
		}
		return line, oversized, err
	}
}

// assistantText extracts the text of one JSONL line. ok is false for lines that
// are blank, not assistant messages, or carry no visible text.
func assistantText(line []byte) (text string, ok bool, err error) {
	if len(strings.TrimSpace(string(line))) == 0 {
		return "", false, nil
	}
	var rec replyLine
	if err := json.Unmarshal(line, &rec); err != nil {
		return "", false, err
	}
	if rec.Type != "assistant" {
		return "", false, nil
	}
	var blocks []replyBlock
	if err := json.Unmarshal(rec.Message.Content, &blocks); err != nil {
		// Not an array (a plain string or absent): no text blocks to take.
		return "", false, nil
	}
	var b strings.Builder
	for _, blk := range blocks {
		if blk.Type == "text" {
			b.WriteString(blk.Text)
		}
	}
	text = b.String()
	if strings.TrimSpace(text) == "" {
		return "", false, nil
	}
	return text, true, nil
}

// replyJSON is the --json output of cci reply. Texts is only set with --all.
type replyJSON struct {
	SessionID string   `json:"session_id"`
	Alias     string   `json:"alias"`
	Text      string   `json:"text"`
	Texts     []string `json:"texts,omitempty"`
}

// runReply handles: cci reply <alias|UUID> [--issue <issue>] [--all] [--json]
// It prints the last assistant text answer of a session, read from its JSONL log.
func (a *App) runReply(_ context.Context, args []string) int {
	fs := flag.NewFlagSet("reply", flag.ContinueOnError)
	fs.SetOutput(a.Stderr)
	issueNum := fs.String("issue", "", "issue number or key")
	project := fs.String("project", "", "project name")
	all := fs.Bool("all", false, "print every assistant reply in order")
	asJSON := fs.Bool("json", false, "print as JSON")
	if err := a.parseFlags(fs, args); err != nil {
		return 1
	}
	remaining := fs.Args()
	if len(remaining) != 1 {
		fmt.Fprintln(a.Stderr, "usage: cci reply <alias|UUID> [--issue <issue>] [--all] [--json]")
		return 1
	}

	proj, issue, alias, err := a.resolveTarget(remaining[0], *issueNum, *project)
	if err != nil {
		fmt.Fprintf(a.Stderr, "ERROR: %v\n", err)
		return 1
	}
	meta, err := a.store().ReadSessionMeta(proj, issue, alias)
	if err != nil {
		fmt.Fprintf(a.Stderr, "ERROR: %v\n", err)
		return 1
	}
	path, err := a.locator().FindBySessionID(meta.SessionID)
	if err != nil {
		fmt.Fprintf(a.Stderr, "ERROR: %v\n", err)
		return 1
	}

	f, err := os.Open(path)
	if err != nil {
		fmt.Fprintf(a.Stderr, "ERROR: open session log: %v\n", err)
		return 1
	}
	texts, stats, err := ExtractAssistantTexts(f, a.Config.MaxLineSizeBytes)
	f.Close()
	if err != nil {
		fmt.Fprintf(a.Stderr, "ERROR: read session log %s: %v\n", path, err)
		return 1
	}
	if stats.ParseErrors > 0 || stats.Oversized > 0 {
		slog.Debug("skipped unreadable lines", "path", path, "parseErrors", stats.ParseErrors, "oversized", stats.Oversized)
	}
	if len(texts) == 0 {
		fmt.Fprintf(a.Stderr, "no assistant reply found for %s (session %s) yet; the session may still be running (log: %s)\n",
			alias, meta.SessionID, path)
		return 1
	}

	last := texts[len(texts)-1]
	if *asJSON {
		out := replyJSON{SessionID: meta.SessionID, Alias: alias, Text: last}
		if *all {
			out.Texts = texts
		}
		enc := json.NewEncoder(a.Stdout)
		enc.SetIndent("", "  ")
		if err := enc.Encode(out); err != nil {
			fmt.Fprintf(a.Stderr, "ERROR: %v\n", err)
			return 1
		}
		return 0
	}
	if !*all {
		fmt.Fprintln(a.Stdout, strings.TrimRight(last, "\n"))
		return 0
	}
	for i, t := range texts {
		if i > 0 {
			fmt.Fprintln(a.Stdout)
		}
		fmt.Fprintf(a.Stdout, "----- [%d/%d] -----\n", i+1, len(texts))
		fmt.Fprintln(a.Stdout, strings.TrimRight(t, "\n"))
	}
	return 0
}
