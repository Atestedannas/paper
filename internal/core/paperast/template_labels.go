package paperast

import "regexp"

var subfigureLabelPattern = regexp.MustCompile(`^\([a-z]\).+\([a-z]\).+`)
var formulaNumberPattern = regexp.MustCompile(`^[（(][0-9]+\.[0-9]+[）)]$`)
