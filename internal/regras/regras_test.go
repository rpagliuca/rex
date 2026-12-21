package regras

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rpagliuca/rex/api"
)

func TestExpandirHash(t *testing.T) {
	arq := filepath.Join(t.TempDir(), "fila.md")
	os.WriteFile(arq, []byte("a"), 0o600)
	got := Expandir("fila {hash:" + arq + "} e {hash:/nao/existe}")
	if got != "fila ca978112 e ausente" {
		t.Fatalf("expandido: %q", got)
	}
}

func TestBloco(t *testing.T) {
	if Bloco(api.Tarefa{Id: "T-0001"}) != "" {
		t.Fatal("tarefa sem regras deveria dar bloco vazio")
	}
	r := "  releia a FILA  "
	b := Bloco(api.Tarefa{Id: "T-0002", Titulo: "Coordenar", Regras: &r})
	if !strings.HasPrefix(b, "Regras contínuas da tarefa T-0002 (Coordenar)") || !strings.HasSuffix(b, "\nreleia a FILA") {
		t.Fatalf("bloco: %q", b)
	}
}
