package servidor

import (
	"strings"
	"testing"
	"time"

	"github.com/rpagliuca/rex/api"
)

func TestSessaoDoLembrete(t *testing.T) {
	a := novoAmbiente(t)
	fuso := time.FixedZone("-03", -3*3600)
	agora := a.relogio(time.Date(2026, 12, 15, 9, 0, 0, 0, fuso))
	quando := agora.Add(time.Hour)

	var req api.Requisito
	org := "Exemplo"
	a.chamar("POST", "/requisitos", "", api.NovoRequisito{Titulo: "Backup restaurável", Organizacao: &org}, 201, &req)

	// Sem tarefa ligada: cria a tarefa com o texto, a organização e o requisito, e liga o lembrete.
	var solto api.Lembrete
	a.chamar("POST", "/lembretes", "", api.NovoLembrete{Texto: "Retomar a restauração do backup\nPRs 8 e 24",
		Curto: ptr("restaurar"), Quando: quando, Organizacao: org, Requisito: &req.Id}, 201, &solto)

	a.chamar("POST", "/lembretes/"+solto.Id+"/sessao", "", api.PedidoDeLancamento{}, 404, nil) // sem lançador

	l := &lancadorFalso{}
	a.servidor.ComLancador(l)
	a.servidor.AoMudarStatus(func(m MudancaDeStatus) { l.mudancas = append(l.mudancas, m) })
	a.chamar("POST", "/lembretes/"+solto.Id+"/sessao", "", api.PedidoDeLancamento{Modelo: ptr("Modelo Z")}, 400, nil)

	var lancada api.Tarefa
	a.chamar("POST", "/lembretes/"+solto.Id+"/sessao", "", api.PedidoDeLancamento{Instrucao: ptr("Comece pelo PR 8.")}, 200, &lancada)
	if lancada.Titulo != "Retomar a restauração do backup" || lancada.Status != api.EmAndamento ||
		lancada.Organizacao != org || lancada.Requisitos == nil || (*lancada.Requisitos)[0] != req.Id ||
		!strings.Contains(lancada.Descricao, solto.Id) {
		t.Fatalf("tarefa criada inesperada: %+v", lancada)
	}
	a.chamar("GET", "/lembretes/"+solto.Id, "", nil, 200, &solto)
	if solto.Tarefa == nil || *solto.Tarefa != lancada.Id || solto.Status != api.Agendado {
		t.Fatalf("o lembrete devia ficar ligado à tarefa nova e intocado: %+v", solto)
	}
	ultima := l.mudancas[len(l.mudancas)-1]
	if ultima.Lancamento == nil || ultima.Lancamento.Instrucao == nil {
		t.Fatalf("lançamento sem instrução: %+v", l.mudancas)
	}
	instrucao := *ultima.Lancamento.Instrucao
	for _, trecho := range []string{solto.Id + " (restaurar)", "PRs 8 e 24", "Organização: Exemplo", "criada agora",
		req.Id + " (Backup restaurável)", "continua aberto", "proximos_lembretes"} {
		if !strings.Contains(instrucao, trecho) {
			t.Fatalf("instrução sem %q:\n%s", trecho, instrucao)
		}
	}
	if !strings.HasSuffix(instrucao, "Comece pelo PR 8.") {
		t.Fatalf("a instrução do pedido devia vir no fim:\n%s", instrucao)
	}

	// Com tarefa ligada e sem sessão: lança nela, com o resumo dela no contexto.
	tarefa := a.tarefa("Banda do backup")
	a.chamar("PATCH", "/tarefas/"+tarefa.Id, "", api.AlteracaoTarefa{Resumo: ptr("Falta mergear o PR 44.")}, 200, nil)
	var ligado api.Lembrete
	a.chamar("POST", "/lembretes", "", api.NovoLembrete{Texto: "banda do backup", Quando: quando, Organizacao: org, Tarefa: &tarefa.Id}, 201, &ligado)
	a.chamar("POST", "/lembretes/"+ligado.Id+"/sessao", "", api.PedidoDeLancamento{}, 200, &lancada)
	if lancada.Id != tarefa.Id || lancada.Status != api.EmAndamento {
		t.Fatalf("devia lançar na tarefa ligada: %+v", lancada)
	}
	instrucao = *l.mudancas[len(l.mudancas)-1].Lancamento.Instrucao
	if !strings.Contains(instrucao, "Falta mergear o PR 44.") || !strings.Contains(instrucao, tarefa.Id+" (Banda do backup)") {
		t.Fatalf("instrução sem a tarefa e o resumo:\n%s", instrucao)
	}

	// Com sessão ativa: o contexto vai, numa linha, para o agente dela; nada é lançado.
	v := &vozFalsa{tela: telaOciosa}
	a.servidor.ComVoz(v)
	s := a.sessao("Claude Opus 5.5 Medium", tarefa.Id)
	antes := len(l.mudancas)
	a.chamar("POST", "/lembretes/"+ligado.Id+"/sessao", "", api.PedidoDeLancamento{Instrucao: ptr("veja o fw2")}, 200, &lancada)
	if len(l.mudancas) != antes || len(v.escritos) != 1 {
		t.Fatalf("devia só escrever na sessão: %d mudanças, escritos %v", len(l.mudancas)-antes, v.escritos)
	}
	escrito := v.escritos[0]
	if strings.Contains(escrito, "\n") || !strings.HasPrefix(escrito, "[rex · lembrete "+ligado.Id+"]") ||
		!strings.Contains(escrito, "continua aberto") || !strings.Contains(escrito, "veja o fw2") {
		t.Fatalf("mensagem inesperada: %q", escrito)
	}
	var eventos []api.Evento
	a.chamar("GET", "/eventos?entidade="+ligado.Id, "", nil, 200, &eventos)
	achou := false
	for _, e := range eventos {
		achou = achou || (e.Tipo == "lembrete_enviado_a_sessao")
	}
	if !achou {
		t.Fatalf("sem evento do envio: %+v", eventos)
	}

	// Na tela de permissão, recusa; lembrete encerrado também.
	v.mudar(func() { v.tela = telaPermissao })
	a.chamar("POST", "/lembretes/"+ligado.Id+"/sessao", "", api.PedidoDeLancamento{}, 409, nil)
	_ = s
	a.chamar("POST", "/lembretes/"+solto.Id+"/cancelamento", "", nil, 200, nil)
	a.chamar("POST", "/lembretes/"+solto.Id+"/sessao", "", api.PedidoDeLancamento{}, 409, nil)
}
