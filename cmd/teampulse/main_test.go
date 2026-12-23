package main

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestVersionLine(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name    string
		version string
		want    string
	}{
		{name: "Success release", version: "v0.1.0", want: "teampulse v0.1.0"},
		{name: "Success plain build", version: version, want: "teampulse dev"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, c.want, versionLine(c.version))
		})
	}
}
