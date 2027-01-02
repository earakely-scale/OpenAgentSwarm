package agree

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
)

// Encode is v in the one form that is hashed, signed, saved and sent. It is read back before anything of it goes out. If that
// gives something else, this seat stops here, before it signs for what it couldn't read after a restart.
func Encode[T any](v T) []byte {
	data, err := proto.Canonical(v)
	if err == nil {
		_, err = Decode[T](data)
	}
	if err != nil {
		panic(fmt.Errorf("agree: %T can't be read back as it was written, so this seat signs nothing for it: %w", v, err))
	}
	return data
}

var errForm = errors.New("it isn't in its canonical form")

// Decode reads what Encode wrote, and refuses any other form of it: a field that it doesn't know, one that is there twice, or an
// empty one that is left out as a rule. So nothing is taken in two forms, of which one has another hash.
func Decode[T any](data []byte) (v T, err error) {
	if err := json.Unmarshal(data, &v); err != nil {
		return v, err
	}
	if again, err := proto.Canonical(v); err != nil || !bytes.Equal(again, data) {
		return v, errForm
	}
	return v, nil
}
