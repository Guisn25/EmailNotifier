package imap
import "testing"

func TestTagGen(t *testing.T){
  var g tagGen
  for i, want := range []string{"A0001", "A0002", "A0003"} {
    if got := g.Next(); got != want {
      t.Errorf("call %d: got %q, want %q", i+1, got, want)
    }
  }
}
