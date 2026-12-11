package filetype

import (
	"errors"
	"io"
	"net/http"
)

const sniffLen = 512

func Sniff(r io.ReadSeeker) (string, error) {
	buf := make([]byte, sniffLen)

	n, err := io.ReadFull(r, buf)
	if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
		return "", err
	}

	if _, err := r.Seek(0, io.SeekStart); err != nil {
		return "", err
	}

	return http.DetectContentType(buf[:n]), nil
}
