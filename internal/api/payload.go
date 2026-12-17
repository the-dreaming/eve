package api

type HookPayload struct {
	Source     string `json:"source"`
	Prompt     string `json:"prompt"`
	SessionID  string `json:"session_id"`
	Transcript string `json:"transcript_path"`
	CWD        string `json:"cwd"`
	Project    string `json:"project,omitempty"`
}

type RecallResponse struct {
	Context string `json:"context"`
}

type IngestPayload struct {
	Path    string `json:"path"`
	Text    string `json:"text,omitempty"`
	Title   string `json:"title,omitempty"`
	Project string `json:"project,omitempty"`
}

type RecallFeedbackPayload struct {
	Feedback string `json:"feedback"`
}
