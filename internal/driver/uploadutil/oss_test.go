package uploadutil

import (
	"net/http"
	"testing"
)

func TestOSSAuthorizationGolden(t *testing.T) {
	headers := http.Header{}
	headers.Set("Content-Type", "application/octet-stream")
	headers.Set("Date", "Wed, 21 Oct 2015 07:28:00 GMT")
	headers.Set("X-OSS-Meta-A", "v1")
	headers.Set("x-oss-meta-b", "  hello   world ")
	headers.Set("x-other", "ignored")
	sub := map[string]string{
		"uploadId": "abc", "partNumber": "2", "uploads": "", "sequential": "true", "ignored": "no",
	}
	wantHeaders := "x-oss-meta-a:v1\nx-oss-meta-b:hello world\n"
	wantResource := "/example-bucket/path/to/file.txt?partNumber=2&sequential=true&uploadId=abc&uploads"
	if got := CanonicalOSSHeaders(headers); got != wantHeaders {
		t.Fatalf("CanonicalOSSHeaders=%q, want %q", got, wantHeaders)
	}
	if got := CanonicalOSSResource("example-bucket", "/path/to/file.txt", sub); got != wantResource {
		t.Fatalf("CanonicalOSSResource=%q, want %q", got, wantResource)
	}
	got, err := OSSAuthorization("PUT", "example-bucket", "/path/to/file.txt", "AK123", "secret456", headers, sub)
	if err != nil {
		t.Fatal(err)
	}
	if want := "OSS AK123:R9cgKGHsOQGpY1/trTpBg4eI/EY="; got != want {
		t.Fatalf("OSSAuthorization=%q, want %q", got, want)
	}
}

func TestOSSAuthorizationDeleteAndNoAllowedSubresources(t *testing.T) {
	headers := http.Header{"x-oss-meta-b": {"a   b"}, "X-OSS-META-A": {"z"}}
	if got, want := CanonicalOSSHeaders(headers), "x-oss-meta-a:z\nx-oss-meta-b:a b\n"; got != want {
		t.Fatalf("CanonicalOSSHeaders=%q, want %q", got, want)
	}
	if got, want := CanonicalOSSResource("b2", "a/b m3u8", map[string]string{"ignored": "x"}), "/b2/a/b m3u8"; got != want {
		t.Fatalf("CanonicalOSSResource=%q, want %q", got, want)
	}
	got, err := OSSAuthorization("DELETE", "b2", "a/b m3u8", "AK2", "sec2", headers, nil)
	if err != nil {
		t.Fatal(err)
	}
	if want := "OSS AK2:BEQndPM0rg8iF2V5PNdawLdecgE="; got != want {
		t.Fatalf("OSSAuthorization=%q, want %q", got, want)
	}
}
