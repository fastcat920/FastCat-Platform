package api

type QRStart struct {
	Name   string `json:"name"`
	Public []byte `json:"public_key"`
}
type QR struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Check   string `json:"check"`
	Expires int64  `json:"expires"`
}
type QRApproval struct {
	ID    string `json:"id"`
	Check string `json:"check"`
}
type PasswordChange struct {
	Old string `json:"old"`
	New string `json:"new"`
}
