package dil

import "fmt"

// selfFiring are the functions of a source that fires or polls by itself:
// two instances of a program with such a source would each fire or poll.
var selfFiring = map[string]bool{
	"timer": true, "quartz": true, "repeater": true, "counter": true,
	"file": true, "ftp": true, "ftps": true, "sftp": true, "smb": true,
	"imaps": true, "googledrive": true,
}

// Singleton reports whether a program may run as one instance only, because
// a flow's source fires or polls by itself, and names the first such source
// in the order of the document, as "flow intake, source tick (timer)". A
// program whose sources all wait for something outside (a listener, a
// channel of the program) is not one.
func Singleton(g *Graph) (bool, string) {
	if g == nil {
		return false, ""
	}
	for _, f := range g.Flows {
		if f.Source == "" {
			continue
		}
		s := f.Step(f.Source)
		if s == nil || !selfFiring[s.Function] {
			continue
		}
		return true, fmt.Sprintf("flow %s, source %s (%s)", f.ID, s.ID, s.Function)
	}
	return false, ""
}
