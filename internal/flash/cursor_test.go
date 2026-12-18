package flash

import (
	"image"
	"testing"
	"time"
)

func TestFullscreenCursor(t *testing.T) {
	start := time.Unix(1, 0)
	position := image.Pt(10, 10)
	var cursor fullscreenCursor
	steps := []struct {
		name       string
		elapsed    time.Duration
		fullscreen bool
		position   image.Point
		wantHidden bool
	}{
		{"enter fullscreen", 0, true, position, false},
		{"idle briefly", time.Second, true, position, false},
		{"idle timeout", 2 * time.Second, true, position, true},
		{"move mouse", 3 * time.Second, true, image.Pt(11, 10), false},
		{"idle again", 5 * time.Second, true, image.Pt(11, 10), true},
		{"exit fullscreen", 6 * time.Second, false, image.Pt(11, 10), false},
		{"reenter fullscreen", 10 * time.Second, true, image.Pt(11, 10), false},
	}

	for _, step := range steps {
		cursor.update(step.fullscreen, step.position, start.Add(step.elapsed))
		if cursor.hidden != step.wantHidden {
			t.Fatalf("%s: hidden = %t, want %t", step.name, cursor.hidden, step.wantHidden)
		}
	}
}
