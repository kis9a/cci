package cci

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"os"

	"github.com/google/uuid"
)

// CloneStats holds statistics from the JSONL clone operation.
// TotalLines and UUIDsRemapped are counted in Pass1 (uuid mapping build).
// ParentsRemapped, UnresolvedParent, and ParseErrors are counted in Pass2 (rewrite).
type CloneStats struct {
	TotalLines       int
	UUIDsRemapped    int
	ParentsRemapped  int
	UnresolvedParent int
	ParseErrors      int
}

// CloneOptions configures JSONL cloning behavior.
type CloneOptions struct {
	SanitizeParent bool   // if true, unresolved parentUuid is set to empty
	Lossless       bool   // if true, unparseable lines are copied raw (debug only)
	SessionIDKey   string // default "sessionId"
	MaxLineSize    int    // max bytes per line; lines exceeding this cause an error
}

// readLine reads a single line (up to '\n') from reader, enforcing maxSize.
// Handles bufio.ErrBufferFull by accumulating chunks until '\n' or EOF,
// returning an error if the accumulated size exceeds maxSize.
// Since max-exceed is treated as fatal (caller stops processing), no drain
// of the remaining line is performed.
func readLine(reader *bufio.Reader, maxSize int) ([]byte, error) {
	var buf []byte
	for {
		chunk, err := reader.ReadSlice('\n')
		if len(buf)+len(chunk) > maxSize {
			return nil, fmt.Errorf("line exceeds max size %d bytes (got >=%d)", maxSize, len(buf)+len(chunk))
		}
		buf = append(buf, chunk...)
		if err == bufio.ErrBufferFull {
			// Incomplete line, continue reading
			continue
		}
		// err is nil (got '\n'), io.EOF, or other error
		return buf, err
	}
}

// CloneJSONL performs a 2-pass clone of a Claude Code session JSONL file.
// It replaces sessionId, uuid, and parentUuid with new values while preserving
// all other fields.
func CloneJSONL(inPath, outPath, newSessionID string, opts CloneOptions) (CloneStats, error) {
	if opts.SessionIDKey == "" {
		opts.SessionIDKey = "sessionId"
	}
	if opts.MaxLineSize == 0 {
		opts.MaxLineSize = 10 * 1024 * 1024
	}

	stats := CloneStats{}

	// === Pass 1: Build UUID mapping ===
	uuidMap := make(map[string]string)

	inFile, err := os.Open(inPath)
	if err != nil {
		return stats, fmt.Errorf("open input JSONL: %w", err)
	}

	reader := bufio.NewReaderSize(inFile, 64*1024)
	for {
		line, err := readLine(reader, opts.MaxLineSize)
		if len(line) > 0 {
			stats.TotalLines++
			var obj map[string]any
			if jsonErr := json.Unmarshal(line, &obj); jsonErr != nil {
				slog.Debug("pass1: json parse error", "line", stats.TotalLines, "error", jsonErr)
				// Don't count parse errors here; Pass2 is the authoritative counter
				continue
			}
			if oldUUID, ok := obj["uuid"].(string); ok && oldUUID != "" {
				if _, exists := uuidMap[oldUUID]; exists {
					slog.Warn("duplicate uuid detected", "uuid", oldUUID, "line", stats.TotalLines)
				}
				uuidMap[oldUUID] = uuid.New().String()
				stats.UUIDsRemapped++
			}
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			inFile.Close()
			return stats, fmt.Errorf("pass1 read: %w", err)
		}
	}
	inFile.Close()

	// === Pass 2: Rewrite and output ===
	inFile, err = os.Open(inPath)
	if err != nil {
		return stats, fmt.Errorf("reopen input JSONL: %w", err)
	}
	defer inFile.Close()

	outFile, err := os.Create(outPath)
	if err != nil {
		return stats, fmt.Errorf("create output JSONL: %w", err)
	}

	writer := bufio.NewWriter(outFile)

	reader = bufio.NewReaderSize(inFile, 64*1024)
	lineNum := 0
	for {
		line, err := readLine(reader, opts.MaxLineSize)
		if len(line) > 0 {
			lineNum++
			var obj map[string]any
			if jsonErr := json.Unmarshal(line, &obj); jsonErr != nil {
				stats.ParseErrors++
				if opts.Lossless {
					slog.Debug("pass2: json parse error, copying raw line (lossless)", "line", lineNum)
					writer.Write(line)
				} else {
					writer.Flush()
					outFile.Close()
					return stats, fmt.Errorf("pass2 line %d: json parse error (use Lossless to copy raw): %w", lineNum, jsonErr)
				}
				continue
			}

			// Replace sessionId
			if _, ok := obj[opts.SessionIDKey]; ok {
				obj[opts.SessionIDKey] = newSessionID
			}

			// Replace uuid
			if oldUUID, ok := obj["uuid"].(string); ok && oldUUID != "" {
				if newUUID, exists := uuidMap[oldUUID]; exists {
					obj["uuid"] = newUUID
				}
			}

			// Replace parentUuid
			if oldParent, ok := obj["parentUuid"].(string); ok && oldParent != "" {
				if newParent, exists := uuidMap[oldParent]; exists {
					obj["parentUuid"] = newParent
					stats.ParentsRemapped++
				} else {
					stats.UnresolvedParent++
					slog.Warn("unresolved parentUuid", "parentUuid", oldParent, "line", lineNum)
					if opts.SanitizeParent {
						obj["parentUuid"] = ""
					}
				}
			}

			out, marshalErr := json.Marshal(obj)
			if marshalErr != nil {
				slog.Warn("pass2: marshal error, writing raw line", "line", lineNum, "error", marshalErr)
				writer.Write(line)
				continue
			}
			writer.Write(out)
			writer.WriteByte('\n')
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			writer.Flush()
			outFile.Close()
			return stats, fmt.Errorf("pass2 read: %w", err)
		}
	}

	if err := writer.Flush(); err != nil {
		outFile.Close()
		return stats, fmt.Errorf("flush output JSONL: %w", err)
	}
	if err := outFile.Close(); err != nil {
		return stats, fmt.Errorf("close output JSONL: %w", err)
	}

	return stats, nil
}
