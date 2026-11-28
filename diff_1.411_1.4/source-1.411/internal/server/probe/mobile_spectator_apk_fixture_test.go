package probe

// A deliberately synthetic, loopback-only fixture for APK/device integration.
// It does not load the player's database or pretend to be a real game session.
import (
	"bytes"
	"crypto/tls"
	"encoding/binary"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestMobileAPKFixture(t *testing.T) {
	path := os.Getenv("QQT_MOBILE_APK_FIXTURE")
	if path == "" {
		t.Skip("explicit local APK fixture only")
	}
	s, m, _, ticket := mobileTestServer(t)
	cert, err := tls.LoadX509KeyPair(filepath.Join(path, "mobile-cert.pem"), filepath.Join(path, "mobile-key.pem"))
	if err != nil {
		t.Fatal(err)
	}
	listener, err := net.Listen("tcp", "127.0.0.1:18444")
	if err != nil {
		t.Fatal(err)
	}
	h := &http.Server{Handler: m}
	defer h.Close()
	defer m.close()
	go h.Serve(tls.NewListener(listener, &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12}))
	fmt.Println("APK fixture ready: loopback:18444, UIN 1, synthetic account password Qqt15test, locked full room 63")
	timer := time.NewTimer(12 * time.Minute)
	defer timer.Stop()
	ticker := time.NewTicker(spectatorFrameInterval)
	defer ticker.Stop()
	frame := 0
	for {
		select {
		case <-timer.C:
			return
		case <-ticker.C:
			if _, err = os.Stat(filepath.Join(path, "fixture-stop")); err == nil {
				return
			}
			imageFrame := image.NewRGBA(image.Rect(0, 0, 600, 520))
			for y := 0; y < 520; y++ {
				for x := 0; x < 600; x++ {
					imageFrame.SetRGBA(x, y, color.RGBA{uint8(20 + x/6), uint8(40 + y/7), 80, 255})
				}
			}
			at := 40 + (frame*5)%510
			frame++
			for y := 200; y < 245; y++ {
				for x := at; x < at+40; x++ {
					imageFrame.SetRGBA(x, y, color.RGBA{100, 240, 195, 255})
				}
			}
			var jpegFrame bytes.Buffer
			_ = jpeg.Encode(&jpegFrame, imageFrame, &jpeg.Options{Quality: 75})
			data := jpegFrame.Bytes()
			text := []byte(fmt.Sprintf("QQTNAMES1\n1,%d,190,cde6bcd232", at+20))
			marker := []byte{255, 239, 0, 0}
			binary.BigEndian.PutUint16(marker[2:], uint16(len(text)+2))
			marker = append(marker, text...)
			data = append(append(append([]byte{}, data[:2]...), marker...), data[2:]...)
			_ = s.spectatorScreenReply("127.0.0.1:9300", screenRequest(ticket, 'P', data))
		}
	}
}
