package model

import (
	"bytes"
	"errors"
	"io"
	"strings"
	"unicode/utf8"

	"github.com/klauspost/compress/zstd"
)

const (
	PromptAuditFlaggedBodyMaxBytes = 64 << 10
	promptAuditWorkBodyMaxBytes    = 32 << 20
)

func CompressPromptAuditWorkBody(payload []byte) ([]byte, error) {
	if len(payload) > promptAuditWorkBodyMaxBytes {
		return nil, errors.New("prompt audit work body exceeds the size limit")
	}
	return encodePromptAuditContent(payload)
}

func DecompressPromptAuditWorkBody(payload []byte) ([]byte, error) {
	return decompressPromptAuditBody(payload, promptAuditWorkBodyMaxBytes)
}

func CompressPromptAuditFlaggedBody(text string) ([]byte, bool, error) {
	text = strings.ToValidUTF8(text, "\uFFFD")
	compressed, err := encodePromptAuditContent([]byte(text))
	if err != nil || len(compressed) <= PromptAuditFlaggedBodyMaxBytes {
		return compressed, false, err
	}
	runes := []rune(text)
	low, high := 0, len(runes)
	var best []byte
	for low <= high {
		middle := low + (high-low)/2
		candidate, compressErr := encodePromptAuditContent([]byte(string(runes[:middle])))
		if compressErr != nil {
			return nil, true, compressErr
		}
		if len(candidate) <= PromptAuditFlaggedBodyMaxBytes {
			best = candidate
			low = middle + 1
		} else {
			high = middle - 1
		}
	}
	if best == nil {
		return nil, true, errors.New("prompt audit flagged body cannot fit the storage limit")
	}
	return best, true, nil
}

func DecompressPromptAuditFlaggedBody(payload []byte) ([]byte, error) {
	if len(payload) == 0 || len(payload) > PromptAuditFlaggedBodyMaxBytes {
		return nil, errors.New("prompt audit flagged body is missing or exceeds the size limit")
	}
	return decompressPromptAuditBody(payload, promptAuditWorkBodyMaxBytes)
}

func decompressPromptAuditBody(payload []byte, limit int64) ([]byte, error) {
	decoder, err := zstd.NewReader(bytes.NewReader(payload), zstd.WithDecoderConcurrency(1), zstd.WithDecoderMaxMemory(128<<20))
	if err != nil {
		return nil, err
	}
	defer decoder.Close()
	decoded, err := io.ReadAll(io.LimitReader(decoder, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(decoded)) > limit {
		return nil, errors.New("prompt audit body exceeds the decompression limit")
	}
	if !utf8.Valid(decoded) {
		return nil, errors.New("prompt audit body is not valid UTF-8")
	}
	return decoded, nil
}
