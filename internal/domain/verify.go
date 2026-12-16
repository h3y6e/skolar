package domain

// VerifyStatus はインストール済みスキルの検証結果を表す
type VerifyStatus string

// verify が報告する状態
const (
	VerifyVerified     VerifyStatus = "verified"
	VerifyModified     VerifyStatus = "modified"
	VerifyUnverifiable VerifyStatus = "unverifiable"
	VerifyLocal        VerifyStatus = "local"
)

// VerifyResult はインストール済みスキルを記録と比較した結果である。Files は記録から
// ファイル単位の比較ができる場合に差異のあるパスを列挙する
type VerifyResult struct {
	SkillName string       `json:"skillName"`
	Status    VerifyStatus `json:"status"`
	Source    string       `json:"source"`
	Files     []string     `json:"files,omitempty"`
	Reason    string       `json:"reason,omitempty"`
	// ManagedBy は記録を書き換えられないスキルを管理しているツールの名前である
	ManagedBy string `json:"managedBy,omitempty"`
	// Reinstall は記録どおりにスキルを復元する add の引数である。add は別名で
	// インストールできないので、ソースと違う名前のスキルでは空である
	Reinstall string `json:"-"`
}
