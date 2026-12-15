package servidor

import (
	"database/sql"
	"fmt"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/rpagliuca/rex/api"
	"github.com/rpagliuca/rex/internal/voz"
)

// limiteDoTitulo: a tarefa criada a partir de um lembrete leva no título o começo do texto dele.
const limiteDoTitulo = 100

// IniciarSessaoDoLembrete leva um lembrete a um agente. Se a tarefa ligada a ele já tem sessão ativa,
// escreve o contexto do lembrete no agente dessa sessão. Senão, sobe um agente na tarefa ligada ou,
// sem ela, numa tarefa nova criada com o texto, a organização e o requisito do lembrete. O lembrete não
// muda de status; o contexto dele vai ao agente como instrução adicional.
func (s *Servidor) IniciarSessaoDoLembrete(w http.ResponseWriter, r *http.Request, id api.Id) {
	n, err := numero(id, "L")
	if err != nil {
		responderErro(w, err)
		return
	}
	var pedido api.PedidoDeLancamento
	if err := ler(r, &pedido); err != nil {
		responderErro(w, err)
		return
	}
	var aberta *string
	err = s.emTransacao(func(tx *sql.Tx) error {
		l, err := s.carregarLembrete(tx, n)
		if err != nil {
			return err
		}
		if err := final(l); err != nil {
			return err
		}
		if l.Tarefa != nil {
			t, err := carregarTarefa(tx, mustNumero(*l.Tarefa, "T"))
			if err != nil {
				return err
			}
			aberta = t.SessaoAtiva
		}
		return nil
	})
	if err != nil {
		responderErro(w, err)
		return
	}
	if aberta != nil {
		s.enviarLembreteASessao(w, r, n, *aberta, pedido.Instrucao)
		return
	}
	if s.lancador == nil {
		responderErro(w, falha(http.StatusNotFound, "o lançador de agentes não está configurado"))
		return
	}
	if err := s.lancador.Validar(&pedido); err != nil {
		responderErro(w, falha(http.StatusBadRequest, "%v", err))
		return
	}
	if err := s.conferirMemoria(r.Context(), pedido.Forcar != nil && *pedido.Forcar); err != nil {
		responderErro(w, err)
		return
	}
	var t int64
	var instrucao string
	var criada *api.Tarefa
	var quem string
	err = s.emTransacao(func(tx *sql.Tx) (err error) {
		if quem, err = autor(tx, r); err != nil {
			return err
		}
		l, err := s.carregarLembrete(tx, n)
		if err != nil {
			return err
		}
		if l.Tarefa != nil {
			t = mustNumero(*l.Tarefa, "T")
		} else {
			nova, err := s.tarefaDoLembrete(tx, quem, l)
			if err != nil {
				return err
			}
			criada = &nova
			t = mustNumero(nova.Id, "T")
			if l, err = s.carregarLembrete(tx, n); err != nil {
				return err
			}
		}
		instrucao, err = s.contextoDoLembrete(tx, l, criada != nil)
		return err
	})
	if err != nil {
		responderErro(w, err)
		return
	}
	if criada != nil {
		s.avisarMudanca(MudancaDeStatus{Tarefa: *criada, Autor: quem})
	}
	instrucao += "\n\n" + instrucaoDoLembrete(idLembrete(n))
	if pedido.Instrucao != nil && !vazio(*pedido.Instrucao) {
		instrucao += "\n\n" + strings.TrimSpace(*pedido.Instrucao)
	}
	pedido.Instrucao = &instrucao
	tarefa, err := s.pedirAgente(t, pedido, func(*sql.Tx) (string, error) { return quem, nil })
	if err != nil {
		responderErro(w, err)
		return
	}
	responder(w, http.StatusOK, tarefa)
}

// instrucaoDoLembrete diz ao agente o que fazer com o lembrete, que continua aberto.
func instrucaoDoLembrete(id string) string {
	return "O lembrete " + id + " continua aberto: levá-lo ao agente não o confirma nem o adia. " +
		"Acompanhe o status dele (proximos_lembretes). Ao entregar ou ficar bloqueado, se ele ainda estiver aberto, " +
		"avise o usuário e sugira, com o seu motivo, confirmá-lo (o trabalho já resolve o que ele lembrava) ou " +
		"deixá-lo aberto até o trabalho ser concluído; confirme só quando o usuário disser."
}

// enviarLembreteASessao escreve o contexto do lembrete, numa linha só, no agente da sessão aberta da
// tarefa dele.
func (s *Servidor) enviarLembreteASessao(w http.ResponseWriter, r *http.Request, n int64, sessao string, extra *string) {
	x, _, err := s.sessaoComAgente(sessao)
	if err != nil {
		responderErro(w, err)
		return
	}
	estado, err := s.telaDaVoz(x)
	if err != nil {
		responderErro(w, err)
		return
	}
	if estado == voz.PedindoPermissao {
		responderErro(w, falha(http.StatusConflict, "o agente da sessão %s está esperando uma escolha na tela: responda antes", x.Id))
		return
	}
	var texto string
	var tarefa api.Tarefa
	var quem string
	err = s.emTransacao(func(tx *sql.Tx) (err error) {
		if quem, err = autor(tx, r); err != nil {
			return err
		}
		l, err := s.carregarLembrete(tx, n)
		if err != nil {
			return err
		}
		if tarefa, err = carregarTarefa(tx, mustNumero(*l.Tarefa, "T")); err != nil {
			return err
		}
		contexto, err := s.contextoDoLembrete(tx, l, false)
		if err != nil {
			return err
		}
		texto = contexto + " " + instrucaoDoLembrete(l.Id) +
			" Diga ao usuário, curto, como este lembrete se relaciona com o trabalho em andamento."
		if extra != nil && !vazio(*extra) {
			texto += " " + strings.TrimSpace(*extra)
		}
		texto = "[rex · lembrete " + l.Id + "] " + strings.Join(strings.Fields(texto), " ") +
			" — (enviado pelo usuário pelo botão do lembrete no frontend)"
		return nil
	})
	if err != nil {
		responderErro(w, err)
		return
	}
	if err := s.voz.Escrever(x, texto); err != nil {
		responderErro(w, err)
		return
	}
	err = s.emTransacao(func(tx *sql.Tx) error {
		return s.registrarEvento(tx, quem, idLembrete(n), "lembrete_enviado_a_sessao", map[string]any{"sessao": x.Id})
	})
	if err != nil {
		responderErro(w, err)
		return
	}
	responder(w, http.StatusOK, tarefa)
}

// tarefaDoLembrete cria a tarefa (a fazer; o lançamento a põe em andamento) e liga o lembrete a ela.
func (s *Servidor) tarefaDoLembrete(tx *sql.Tx, quem string, l api.Lembrete) (api.Tarefa, error) {
	titulo := strings.TrimSpace(strings.SplitN(l.Texto, "\n", 2)[0])
	if utf8.RuneCountInString(titulo) > limiteDoTitulo {
		titulo = strings.TrimSpace(string([]rune(titulo)[:limiteDoTitulo-1])) + "…"
	}
	descricao := fmt.Sprintf("Criada a partir do lembrete %s.\n\n%s", l.Id, l.Texto)
	criada, err := s.inserirTarefa(tx, quem, titulo, descricao, l.Organizacao, api.AFazer, nil)
	if err != nil {
		return criada, err
	}
	t := mustNumero(criada.Id, "T")
	if l.Requisito != nil {
		r, err := numero(*l.Requisito, "R")
		if err != nil {
			return criada, err
		}
		if _, err := tx.Exec(`INSERT OR IGNORE INTO tarefa_requisito (tarefa_id, requisito_id) VALUES (?, ?)`, t, r); err != nil {
			return criada, err
		}
	}
	n := mustNumero(l.Id, "L")
	if _, err := tx.Exec(`UPDATE lembretes SET tarefa_id = ?, atualizado_em = ? WHERE id = ?`, t, s.momento(), n); err != nil {
		return criada, err
	}
	if err := s.registrarEvento(tx, quem, l.Id, "lembrete_alterado", map[string]any{"tarefa_id": t}); err != nil {
		return criada, err
	}
	return carregarTarefa(tx, t)
}

// contextoDoLembrete monta a instrução que o agente recebe: o lembrete por inteiro e o que fazer
// com ele, que continua aberto.
func (s *Servidor) contextoDoLembrete(tx *sql.Tx, l api.Lembrete, tarefaNova bool) (string, error) {
	var b strings.Builder
	fmt.Fprintf(&b, "Sessão iniciada a partir do lembrete %s", l.Id)
	if l.Curto != nil {
		fmt.Fprintf(&b, " (%s)", *l.Curto)
	}
	b.WriteString(", pelo botão do lembrete no frontend.\n\n")
	fmt.Fprintf(&b, "- Texto: %s\n", l.Texto)
	fmt.Fprintf(&b, "- Janela: %s\n", janelaDoLembrete(l))
	fmt.Fprintf(&b, "- Status: %s", l.Status)
	if l.Adiamentos > 0 {
		fmt.Fprintf(&b, ", adiado %d×", l.Adiamentos)
	}
	b.WriteString("\n")
	fmt.Fprintf(&b, "- Organização: %s\n", l.Organizacao)
	fmt.Fprintf(&b, "- Criado por: %s, em %s\n", l.Autor, l.CriadoEm.In(l.Quando.Location()).Format("02/01/2006 15:04"))
	if l.Recorrencia != nil {
		fmt.Fprintf(&b, "- Recorrência: %s\n", *l.Recorrencia)
	}
	if l.Tarefa != nil {
		t, err := carregarTarefa(tx, mustNumero(*l.Tarefa, "T"))
		if err != nil {
			return "", err
		}
		if tarefaNova {
			fmt.Fprintf(&b, "- Tarefa: %s, criada agora a partir deste lembrete (escolha os componentes e confira o requisito)\n", t.Id)
		} else {
			fmt.Fprintf(&b, "- Tarefa: %s (%s)\n", t.Id, t.Titulo)
			if !vazio(t.Resumo) {
				fmt.Fprintf(&b, "- Resumo da tarefa para retomar:\n%s\n", recuar(t.Resumo))
			}
		}
	}
	if l.Requisito != nil {
		req, err := carregarRequisito(tx, mustNumero(*l.Requisito, "R"))
		if err != nil {
			return "", err
		}
		fmt.Fprintf(&b, "- Requisito: %s (%s)\n", req.Id, req.Titulo)
	}
	return b.String(), nil
}

// janelaDoLembrete descreve quando o lembrete vale, no fuso em que foi pedido.
func janelaDoLembrete(l api.Lembrete) string {
	loc := l.Quando.Location()
	inicio := l.Quando.Format("02/01/2006 15:04")
	if l.Fim == nil {
		return fmt.Sprintf("%s às %s", l.Precisao, inicio)
	}
	return fmt.Sprintf("%s, de %s até %s", l.Precisao, inicio, l.Fim.In(loc).Format("02/01/2006 15:04"))
}

// recuar indenta um texto de várias linhas para caber num item de lista.
func recuar(texto string) string {
	linhas := strings.Split(strings.TrimSpace(texto), "\n")
	for i, x := range linhas {
		linhas[i] = "  " + x
	}
	return strings.Join(linhas, "\n")
}
