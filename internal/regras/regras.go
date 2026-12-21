// Package regras monta o texto das regras contínuas das tarefas de uma sessão: o que o hook do
// agente lançado (rex regras) injeta a cada mensagem e depois de cada compactação do chat.
package regras

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"regexp"
	"strings"

	"github.com/rpagliuca/rex/api"
)

var marcaDeHash = regexp.MustCompile(`\{hash:([^}]+)\}`)

// Expandir troca cada {hash:/caminho} pelos 8 primeiros dígitos do sha256 do arquivo (ou
// "ausente"): o agente vê numa linha se o arquivo mudou desde a última leitura, sem relê-lo.
func Expandir(texto string) string {
	return marcaDeHash.ReplaceAllStringFunc(texto, func(m string) string {
		caminho := strings.TrimSpace(marcaDeHash.FindStringSubmatch(m)[1])
		b, err := os.ReadFile(caminho)
		if err != nil {
			return "ausente"
		}
		s := sha256.Sum256(b)
		return hex.EncodeToString(s[:])[:8]
	})
}

// Bloco é o texto de uma tarefa com regras; vazio se ela não tem.
func Bloco(t api.Tarefa) string {
	if t.Regras == nil || strings.TrimSpace(*t.Regras) == "" {
		return ""
	}
	return fmt.Sprintf("Regras contínuas da tarefa %s (%s), do rex: valem acima de tudo o que o chat disser.\n%s",
		t.Id, t.Titulo, Expandir(strings.TrimSpace(*t.Regras)))
}

// DaSessao junta os blocos das tarefas da sessão (ou só da tarefa, sem sessão).
func DaSessao(ctx context.Context, c *api.Client, sessao, tarefa string) (string, error) {
	ids := []string{}
	if sessao != "" {
		var s api.Sessao
		resp, err := c.ObterSessao(ctx, sessao)
		if err := ler(resp, err, &s); err != nil {
			return "", err
		}
		ids = s.Tarefas
	} else if tarefa != "" {
		ids = []string{tarefa}
	}
	var blocos []string
	for _, id := range ids {
		var t api.Tarefa
		resp, err := c.ObterTarefa(ctx, id)
		if err := ler(resp, err, &t); err != nil {
			return "", err
		}
		if b := Bloco(t); b != "" {
			blocos = append(blocos, b)
		}
	}
	return strings.Join(blocos, "\n\n"), nil
}

func ler(resp *http.Response, err error, alvo any) error {
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	corpo, _ := io.ReadAll(resp.Body)
	if resp.StatusCode/100 != 2 {
		return fmt.Errorf("%s: %s", resp.Status, strings.TrimSpace(string(corpo)))
	}
	return json.Unmarshal(corpo, alvo)
}
