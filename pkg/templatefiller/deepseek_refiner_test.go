package templatefiller

import "testing"

type countingDeepSeekClient struct{ calls int }

func (c *countingDeepSeekClient) ChatCompletion(string) (string, error) {
	c.calls++
	return "[]", nil
}

func TestRefinerNeverSendsDocumentText(t *testing.T) {
	client := &countingDeepSeekClient{}
	want := ClassificationResult{Paragraphs: []ClassificationParagraph{{Index: 7, Type: "body", Text: "student private text"}}}
	got, err := NewDeepSeekRefiner(client).RefineClassification(want)
	if err != nil || client.calls != 0 || len(got.Paragraphs) != 1 || got.Paragraphs[0] != want.Paragraphs[0] {
		t.Fatalf("refiner must preserve input without external call: got=%+v calls=%d err=%v", got, client.calls, err)
	}
}
