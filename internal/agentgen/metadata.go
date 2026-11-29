package agentgen

import (
	"fmt"
)

// JobMetadata is the fixed JOB.md content, independent of prompt customization.
func JobMetadata(spec InputSpec) string {
	metadata := fmt.Sprintf("job: %s\nnamespace: %s\nlanguage: %s\n", spec.JobID, spec.Namespace, spec.Language)
	if spec.InputURL != "" || spec.OutputURL != "" {
		metadata += fmt.Sprintf("input: %s\noutput: %s\n", spec.InputURL, spec.OutputURL)
	}
	return metadata
}
