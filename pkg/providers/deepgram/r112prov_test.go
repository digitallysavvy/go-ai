package deepgram

import (
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/providerutils/websocket/wstest"
)

// A clean finish closes the speech socket with exactly one 1000 frame (TS
// connection.close(1000)); a second close frame after it breaks RFC 6455.
func TestR112provSpeechCleanCloseSendsOneFrame(t *testing.T) {
	codes := wstest.RecordCloseFrames(t)
	srv := r110s3NewServer(t)
	s, c, _ := r110s3Live(t, srv)
	s.closeConn(true)
	c.drainClient(t)
	_ = s.Close()
	if got := codes(); !reflect.DeepEqual(got, []int{1000}) {
		t.Fatalf("close frames on the wire = %v, want [1000]", got)
	}
}
