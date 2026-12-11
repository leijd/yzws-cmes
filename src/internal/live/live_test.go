package live

import (
	"testing"
	"time"

	"clothp/internal/config"
	"clothp/internal/httpapi"
)

func TestHubFrameBroadcastAndViewers(t *testing.T) {
	h := NewHub()
	ch, count, unsub := h.Subscribe("t1", "s1", "c1", viewerInfo{userID: "u1"})
	if count != 1 {
		t.Fatalf("viewer count = %d, want 1", count)
	}
	// 同一用户第二连接不重复计数
	_, count2, unsub2 := h.Subscribe("t1", "s1", "c2", viewerInfo{userID: "u1"})
	if count2 != 1 {
		t.Fatalf("distinct viewer count = %d, want 1", count2)
	}
	seq := h.PublishFrame("t1", "s1", []byte("jpeg-bytes"))
	if seq != 1 {
		t.Fatalf("frame seq = %d, want 1", seq)
	}
	deadline := time.Now().Add(2 * time.Second)
	got := false
	for time.Now().Before(deadline) && !got {
		select {
		case ev := <-ch:
			if ev.Type == "frame" && string(ev.Frame) == "jpeg-bytes" {
				got = true
			}
		case <-time.After(200 * time.Millisecond):
		}
	}
	if !got {
		t.Fatal("subscriber did not receive frame")
	}
	frame, fseq, _, viewers, online, _ := h.Snapshot("t1", "s1")
	if string(frame) != "jpeg-bytes" || fseq != 1 || viewers != 1 || !online {
		t.Fatalf("snapshot frame=%q seq=%d viewers=%d online=%v", frame, fseq, viewers, online)
	}
	unsub()
	unsub2()
	if _, _, _, viewers, _, _ := h.Snapshot("t1", "s1"); viewers != 0 {
		t.Fatalf("viewers after unsubscribe = %d, want 0", viewers)
	}
}

func TestTicketRoundTripAndTamper(t *testing.T) {
	s := &server{api: &httpapi.API{Config: config.Config{JWTSecret: "test-secret"}}}
	tok := s.issueTicket(ticketClaims{TenantID: "t1", RoomID: "r1", SessionID: "s1", UserID: "u1"})
	c, err := s.parseTicket(tok)
	if err != nil {
		t.Fatal(err)
	}
	if c.TenantID != "t1" || c.SessionID != "s1" || c.UserID != "u1" {
		t.Fatalf("claims = %+v", c)
	}
	if _, err := s.parseTicket(tok + "x"); err == nil {
		t.Fatal("tampered ticket accepted")
	}
	other := &server{api: &httpapi.API{Config: config.Config{JWTSecret: "other-secret"}}}
	if _, err := other.parseTicket(tok); err == nil {
		t.Fatal("ticket with wrong secret accepted")
	}
}
