package contests

import (
	"fmt"
	"sync"
	"testing"
)

func TestNegotiatedArchiveConcurrentFirstFramesNeverMixFormats(t *testing.T) {
	for iteration := 0; iteration < 8; iteration++ {
		t.Run(fmt.Sprint(iteration), func(t *testing.T) {
			a, root, id := negotiatedArchive(t)
			key, asset := sceneMaterialFixture(t, false)
			jpeg := negotiatedViewportJPEG(t)
			start := make(chan struct{})
			results := make(chan error, 2)
			var workers sync.WaitGroup
			workers.Add(3)
			go func() {
				defer workers.Done()
				<-start
				results <- a.Scene(100, sceneFrameFixture(t, 1, key), map[string][]byte{key: asset})
			}()
			go func() {
				defer workers.Done()
				<-start
				results <- a.Frame(100, jpeg)
			}()
			go func() {
				defer workers.Done()
				<-start
				if err := a.Event(100, []byte(`{"kind":"concurrent"}`)); err != nil {
					t.Error(err)
				}
			}()
			close(start)
			workers.Wait()
			close(results)
			accepted := 0
			for err := range results {
				if err == nil {
					accepted++
				}
			}
			if accepted != 1 || a.NegotiatingFormat() {
				t.Fatalf("both initial formats accepted or neither fixed: %d", accepted)
			}
			scene := a.SceneFormat()
			var err error
			if scene {
				err = a.Scene(1100, sceneFrameFixture(t, 2, key), map[string][]byte{key: asset})
			} else {
				err = a.Frame(1100, jpeg)
			}
			if err != nil {
				t.Fatal(err)
			}
			summary, err := a.Close(1500)
			if err != nil || summary.Frames != 2 || summary.Events != 2 || !summary.VideoComplete {
				t.Fatalf("corrupt concurrent journal summary: %+v %v", summary, err)
			}
			replay, err := OpenReplay(root, id, summary.SHA256)
			if err != nil {
				t.Fatal("concurrent format selection produced a mixed or unreadable archive", err)
			}
			defer replay.Close()
			if replay.SceneFormat() != scene || !replay.CompleteVideo(1500) {
				t.Fatal("selected format or coverage changed at replay verification")
			}
		})
	}
}
