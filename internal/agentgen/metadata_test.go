package agentgen

import "testing"

func TestJobMetadataContainsOnlyJobMetadata(t *testing.T) {
	spec := InputSpec{
		JobID:     "job-123",
		Namespace: "project-456",
		Language:  "en-GB",
		InputURL:  "https://kioku.test/jobs/job-123/input",
		OutputURL: "https://kioku.test/jobs/job-123/output",
		Inbox:     []InboxText{{Text: "source content"}},
		Wiki:      map[string]string{"wiki/index.md": "existing wiki"},
	}
	want := "job: job-123\n" +
		"namespace: project-456\n" +
		"language: en-GB\n" +
		"input: https://kioku.test/jobs/job-123/input\n" +
		"output: https://kioku.test/jobs/job-123/output\n"
	if got := JobMetadata(spec); got != want {
		t.Fatalf("JobMetadata() = %q, want %q", got, want)
	}
	spec.InputURL, spec.OutputURL = "", ""
	if got, want := JobMetadata(spec), "job: job-123\nnamespace: project-456\nlanguage: en-GB\n"; got != want {
		t.Fatalf("file metadata = %q, want %q", got, want)
	}
}
