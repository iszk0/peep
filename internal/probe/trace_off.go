//go:build !peepstress

package probe

type receiveTrace struct{}

func (*receiveTrace) record([]byte) {}
func (receiveTrace) finish(string)  {}
