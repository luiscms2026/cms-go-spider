package storage

import (
	"bytes"
	"io"
	"net/http"
	"testing"
	"time"

	"github.com/disintegration/imaging"
)

// Official EXIF orientation JPEG from github.com/disintegration/imaging testdata.
const realEXIFJPEGOrientation6 = "https://raw.githubusercontent.com/disintegration/imaging/master/testdata/orientation_6.jpg"

// TestRealJPEGDownloadEXIFImagingAutoOrientationChangesBounds downloads a real JPEG with EXIF and
// checks that imaging.AutoOrientation(true) changes decoded bounds vs default decode.
// SaveFromURL does not re-encode with EXIF (raw bytes are stored); this only documents library behavior.
func TestRealJPEGDownloadEXIFImagingAutoOrientationChangesBounds(t *testing.T) {
	client := &http.Client{Timeout: 25 * time.Second}
	resp, err := client.Get(realEXIFJPEGOrientation6)
	if err != nil {
		t.Skip("network unavailable:", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Skip("unexpected HTTP status:", resp.Status)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil || len(raw) < 200 {
		t.Fatalf("read body: err=%v len=%d", err, len(raw))
	}

	no, err := imaging.Decode(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	yes, err := imaging.Decode(bytes.NewReader(raw), imaging.AutoOrientation(true))
	if err != nil {
		t.Fatal(err)
	}
	rbNo := no.Bounds()
	rbYes := yes.Bounds()
	if rbNo.Dx() == rbYes.Dx() && rbNo.Dy() == rbYes.Dy() {
		t.Fatalf("expected EXIF sample to change bounds; both are %v", rbNo)
	}
}
