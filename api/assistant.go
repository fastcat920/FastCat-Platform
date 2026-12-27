package api

// AI configuration is scoped to the support workspace. Credentials are accepted
// only by the write endpoint and never form part of a read contract.
type AIRecord struct {
	ID       string `json:"id"`
	Revision int64  `json:"revision"`
}
type AIProvider struct {
	AIRecord
	Name       string `json:"name"`
	Protocol   string `json:"protocol"`
	Endpoint   string `json:"endpoint"`
	Enabled    bool   `json:"enabled"`
	Configured bool   `json:"configured"`
}
type AIModel struct {
	InputRate   float64 `json:"input_rate"`
	OutputRate  float64 `json:"output_rate"`
	DailyBudget float64 `json:"daily_budget"`
	AIRecord
	Provider  string `json:"provider"`
	Name      string `json:"name"`
	Model     string `json:"model"`
	Kind      string `json:"kind"`
	Enabled   bool   `json:"enabled"`
	Default   bool   `json:"default"`
	MaxTokens int    `json:"max_tokens"`
}
type DialogueSettings struct {
	Turns     int  `json:"turns"`
	Minutes   int  `json:"minutes"`
	WaitMS    int  `json:"wait_ms"`
	MaxWaitMS int  `json:"max_wait_ms"`
	Follow    bool `json:"follow"`
	Compact   bool `json:"compact"`
	Resume    bool `json:"resume"`
}
type AIAgent struct {
	Dialogue   DialogueSettings `json:"dialogue"`
	Business   bool             `json:"business"`
	Autonomous bool             `json:"autonomous"`
	AIRecord
	Name         string   `json:"name"`
	Profession   string   `json:"profession"`
	Description  string   `json:"description"`
	Instructions string   `json:"instructions"`
	Model        string   `json:"model"`
	Fallback     string   `json:"fallback"`
	Scope        string   `json:"scope"`
	Collections  []string `json:"collections"`
	Detail       string   `json:"detail"`
	Markdown     bool     `json:"markdown"`
	Datetime     bool     `json:"datetime"`
	Enabled      bool     `json:"enabled"`
}
type KnowledgeCollection struct {
	AutoReply bool   `json:"auto_reply"`
	Mode      string `json:"mode"`
	Embedding string `json:"embedding"`
	Indexed   int    `json:"indexed"`
	Chunks    int    `json:"chunks"`
	AIRecord
	Name        string `json:"name"`
	Description string `json:"description"`
	Enabled     bool   `json:"enabled"`
}
type KnowledgeDocument struct {
	AIRecord
	Collection string `json:"collection"`
	Name       string `json:"name"`
	Body       string `json:"body,omitempty"`
	Source     string `json:"source"`
	Enabled    bool   `json:"enabled"`
	Updated    int64  `json:"updated"`
	Chunks     int    `json:"chunks"`
}
type KnowledgeMatch struct {
	Document   string  `json:"document"`
	Name       string  `json:"name"`
	Collection string  `json:"collection"`
	Chunk      int     `json:"chunk"`
	Body       string  `json:"body"`
	Score      float64 `json:"score"`
}
type AIAnswer struct {
	Context  []string         `json:"context,omitempty"`
	Merged   int              `json:"merged,omitempty"`
	Text     string           `json:"text"`
	Model    string           `json:"model"`
	Fallback bool             `json:"fallback"`
	Sources  []KnowledgeMatch `json:"sources"`
}
type AIUsage struct {
	Reason   string  `json:"reason"`
	Cost     float64 `json:"cost"`
	Provider string  `json:"provider"`
	Model    string  `json:"model"`
	Purpose  string  `json:"purpose"`
	Success  bool    `json:"success"`
	Input    int     `json:"input"`
	Output   int     `json:"output"`
	Duration int64   `json:"duration"`
	At       int64   `json:"at"`
}
