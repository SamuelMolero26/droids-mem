package main

import "testing"

func TestGraphTarget(t *testing.T) {
	cases := []struct {
		name    string
		args    []string
		flag    string
		want    string
		wantErr bool
	}{
		{"positional", []string{"internal/store"}, "", "internal/store", false},
		{"flag", nil, "internal/store", "internal/store", false},
		{"both conflict", []string{"a"}, "b", "", true},
		{"neither", nil, "", "", true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := graphTarget(c.args, c.flag, "package")
			if (err != nil) != c.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, c.wantErr)
			}
			if got != c.want {
				t.Fatalf("got %q, want %q", got, c.want)
			}
		})
	}
}
