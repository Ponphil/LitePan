package playback

import (
	"context"
	"io"
	"os"

	"litepan/internal/domain"
)

const localTransferChunkSize = 256 << 10

func copyLocalOriginalFull(ctx context.Context, w io.Writer, localPath string) (int64, error) {
	f, err := os.Open(localPath)
	if err != nil {
		return 0, domain.Wrap(domain.CodeDriverError, err)
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return 0, domain.Wrap(domain.CodeDriverError, err)
	}
	if !info.Mode().IsRegular() {
		return 0, domain.Errorf(domain.CodeValidation, "源文件不是普通文件")
	}
	buf := make([]byte, localTransferChunkSize)
	var written int64
	for {
		if err := ctx.Err(); err != nil {
			return written, err
		}
		n, readErr := f.Read(buf)
		if n > 0 {
			writtenN, writeErr := w.Write(buf[:n])
			written += int64(writtenN)
			if writeErr != nil {
				return written, domain.Wrap(domain.CodeDriverError, writeErr)
			}
			if writtenN != n {
				return written, io.ErrShortWrite
			}
		}
		if readErr == io.EOF {
			return written, nil
		}
		if readErr != nil {
			return written, domain.Wrap(domain.CodeDriverError, readErr)
		}
	}
}

func downloadLocalOriginalRange(ctx context.Context, w io.WriterAt, localPath string, start, end int64, progress func(int64, int64) error) (int64, error) {
	f, err := os.Open(localPath)
	if err != nil {
		return start, domain.Wrap(domain.CodeDriverError, err)
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return start, domain.Wrap(domain.CodeDriverError, err)
	}
	if !info.Mode().IsRegular() {
		return start, domain.Errorf(domain.CodeValidation, "源文件不是普通文件")
	}
	if end >= info.Size() {
		return start, domain.Errorf(domain.CodeValidation, "下载区间超出源文件大小")
	}
	remaining := end - start + 1
	offset := start
	buf := make([]byte, localTransferChunkSize)
	for remaining > 0 {
		if err := ctx.Err(); err != nil {
			return offset, err
		}
		chunk := buf
		if int64(len(chunk)) > remaining {
			chunk = chunk[:remaining]
		}
		n, readErr := f.ReadAt(chunk, offset)
		if n > 0 {
			writtenN, writeErr := w.WriteAt(chunk[:n], offset)
			offset += int64(writtenN)
			remaining -= int64(writtenN)
			if writeErr != nil {
				return offset, domain.Wrap(domain.CodeDriverError, writeErr)
			}
			if writtenN != n {
				return offset, io.ErrShortWrite
			}
			if progress != nil {
				if err := progress(int64(n), offset); err != nil {
					return offset, err
				}
			}
		}
		if readErr == io.EOF {
			if remaining > 0 {
				return offset, domain.Errorf(domain.CodeDriverError, "源文件在读取期间缩短")
			}
			break
		}
		if readErr != nil {
			return offset, domain.Wrap(domain.CodeDriverError, readErr)
		}
	}
	return offset, nil
}
