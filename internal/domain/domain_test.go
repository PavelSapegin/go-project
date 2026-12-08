package domain

import (
	"reflect"
	"testing"
)

func TestTokenize(t *testing.T) {
	tests := []struct {
		name     string
		text    string
		want	 []string
	}{
		{
			name: "latin title and case folding",
			text: "Solaris: 1972!",
			want: []string{"solaris", "1972"},
		},
		{
			name: "cyrillic and punctuation",
			text: "Андрей Тарковский — Сталкер",
			want: []string{"андрей", "тарковский", "сталкер"},
		},
		{
			name: "punctuation only",
			text: "   --- !!! ??? ",
			want: []string{},
		},
		{
			name: "empty string",
			text: "",
			want: []string{},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := Tokenize(tt.text)
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("Tokenize() = %v, want %v", got, tt.want)
			}
		})
}
}