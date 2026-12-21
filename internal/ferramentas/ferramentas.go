// Package ferramentas expõe a API do rex como servidor MCP para agentes de IA.
//
// É uma camada fina sobre a API HTTP: quem escreve no banco continua sendo só o servidor.
// Cada processo MCP corresponde a um chat do agente e guarda o token da sessão aberta nele;
// o token nunca aparece nas respostas, e toda escrita feita depois de iniciar a sessão é
// atribuída a ela.
package ferramentas

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/rpagliuca/rex/api"
)

// Ferramentas guarda o cliente da API e a sessão aberta neste processo.
type Ferramentas struct {
	cliente *api.Client
	// ambiente lê as variáveis que o cliente do agente passa ao processo MCP, como
	// CLAUDE_EFFORT e CLAUDE_CODE_SESSION_ID. Substituível nos testes.
	ambiente func(string) string
	// journals é a raiz onde cada sessão ganha a pasta do seu journal; vazio desliga.
	journals string
	// ouvir marca as novidades de voz_situacao como ouvidas: só o conector do app do Claude, que fala
	// o que recebe ao usuário. Nas ferramentas de um agente, ler não muda nada.
	ouvir bool

	mu     sync.Mutex
	sessao string
	token  string
	// adotada diz que a sessão veio pronta do lançador (REX_SESSAO e REX_TOKEN), e
	// conferida indica que o ambiente já foi lido.
	adotada   bool
	conferida bool
}

// Novo cria as ferramentas apontando para a API no endereço dado.
func Novo(endereco string) (*Ferramentas, error) {
	cliente, err := api.NewClient(endereco)
	if err != nil {
		return nil, err
	}
	return &Ferramentas{cliente: cliente, ambiente: os.Getenv}, nil
}

// NovoEmProcesso cria as ferramentas chamando a API direto no handler, sem rede: é o caso do
// conector remoto, servido pelo próprio rex.
func NovoEmProcesso(h http.Handler) *Ferramentas {
	cliente, _ := api.NewClient("http://rex", api.WithHTTPClient(emProcesso{h}))
	return &Ferramentas{cliente: cliente, ambiente: func(string) string { return "" }, ouvir: true}
}

type emProcesso struct{ h http.Handler }

func (e emProcesso) Do(r *http.Request) (*http.Response, error) {
	w := httptest.NewRecorder()
	e.h.ServeHTTP(w, r)
	return w.Result(), nil
}

// ComJournals faz cada sessão iniciada sem journal ganhar a pasta <dir>/<S-0001>/journal.md.
func (f *Ferramentas) ComJournals(dir string) *Ferramentas {
	f.journals = dir
	return f
}

// Servidor monta o servidor MCP com todas as ferramentas registradas.
func (f *Ferramentas) Servidor() *mcp.Server {
	s := mcp.NewServer(&mcp.Implementation{Name: "rex", Version: "0.1.0"}, &mcp.ServerOptions{
		Instructions: ("Tarefas e Sessões de Trabalho do rex. Regra: toda sessão de trabalho é registrada " +
			"antes da primeira ação que muda estado, qualquer que seja a origem do chat (carregue a skill rex). " +
			"Comece por sessao_atual (o lançador pode já ter aberto a sua); senão, iniciar_sessao na tarefa, ou sem " +
			"tarefa e depois criar_tarefa + vincular_tarefa. A mensagem ao usuário é sempre a última coisa do turno, depois de " +
			"toda ferramenta: texto escrito antes de uma ferramenta fica recolhido e não chega a ele. " +
			"Ao terminar, encerrar_sessao com um resumo para o próximo agente."),
	})

	mcp.AddTool(s, &mcp.Tool{Name: "obter_tarefa", Description: descricoes["obter_tarefa"]}, f.obterTarefa)
	mcp.AddTool(s, &mcp.Tool{Name: "consultar_tarefas", Description: descricoes["consultar_tarefas"]}, f.consultarTarefas)
	mcp.AddTool(s, &mcp.Tool{Name: "criar_tarefa", Description: descricoes["criar_tarefa"]}, f.criarTarefa)
	mcp.AddTool(s, &mcp.Tool{Name: "alterar_tarefa", Description: "Altera campos de uma tarefa. Status: a_fazer, em_andamento, pausada, bloqueada, em_validacao, concluida (entregue) ou cancelada (não queremos mais fazer: não é entrega nem trabalho em aberto para os requisitos). regras: as regras contínuas, inteiras; o agente lançado para a tarefa as recebe a cada mensagem e depois de cada compactação, acima do chat (curtas: custam tokens em toda mensagem)."}, f.alterarTarefa)
	mcp.AddTool(s, &mcp.Tool{Name: "historico_da_tarefa", Description: "Lista as sessões que trabalharam na tarefa, da mais recente para a mais antiga."}, f.historicoDaTarefa)
	mcp.AddTool(s, &mcp.Tool{Name: "iniciar_sessao", Description: "Abre a Sessão de Trabalho deste chat, nas tarefas dadas ou sem nenhuma (vincule depois). Cria a pasta do journal. Recusa tarefa que já tem sessão ativa."}, f.iniciarSessao)
	mcp.AddTool(s, &mcp.Tool{Name: "sessao_atual", Description: "Mostra a Sessão de Trabalho aberta neste chat."}, f.sessaoAtual)
	mcp.AddTool(s, &mcp.Tool{Name: "vincular_tarefa", Description: "Liga mais uma tarefa à sessão deste chat."}, f.vincularTarefa)
	mcp.AddTool(s, &mcp.Tool{Name: "atualizar_journal", Description: "Atualiza os localizadores do journal e dos artefatos da sessão deste chat."}, f.atualizarJournal)
	mcp.AddTool(s, &mcp.Tool{Name: "renomear_sessao", Description: "Troca o nome curto deste agente (tmux e remote-control, o que o usuário vê na lista do Claude Code web). Use quando o nome não disser mais o assunto do trabalho."}, f.renomearSessao)
	mcp.AddTool(s, &mcp.Tool{Name: "encerrar_sessao", Description: "Encerra a sessão deste chat e grava o resumo em cada tarefa dela."}, f.encerrarSessao)
	mcp.AddTool(s, &mcp.Tool{Name: "encerrar_sessao_orfa", Description: descricoes["encerrar_sessao_orfa"]}, f.encerrarSessaoOrfa)
	mcp.AddTool(s, &mcp.Tool{Name: "repassar_sessao", Description: "Troca de agente: encerra a sessão deste chat e abre outra com o agente novo, nas mesmas tarefas."}, f.repassarSessao)
	mcp.AddTool(s, &mcp.Tool{Name: "buscar_requisitos", Description: "Busca requisitos por palavras (título pesa mais; sem acento; prefixo). Devolve só id, título, estado e componentes dos mais relevantes. Use antes de criar um requisito ou ligar uma tarefa."}, f.buscarRequisitos)
	mcp.AddTool(s, &mcp.Tool{Name: "arvore_de_requisitos", Description: "A cadeia de requisitos em texto (id, [pontos · fatia entre irmãos · peso no total] e título, indentada; irmãos do mais ao menos importante), a partir do zero da organização; com componente, só os dele e os ancestrais. Use para escolher o pai de um requisito novo ou para a triagem por pontos: custa mais que buscar."}, f.arvoreDeRequisitos)
	mcp.AddTool(s, &mcp.Tool{Name: "obter_requisito", Description: "Obtém um requisito: trilhas até o zero (em títulos), origem, cadeia (deriva_de acima, derivados abaixo), componentes e tarefas que tentam atendê-lo."}, f.obterRequisito)
	mcp.AddTool(s, &mcp.Tool{Name: "criar_requisito", Description: "Cria um requisito, com origem e os requisitos dos quais deriva (a organização vem do primeiro, se omitida)."}, f.criarRequisito)
	mcp.AddTool(s, &mcp.Tool{Name: "alterar_requisito", Description: "Altera título, descrição, organização ou origem de um requisito. A importância não fica aqui: é dada em pontos na ligação com cada pai (definir_pontos)."}, f.alterarRequisito)
	mcp.AddTool(s, &mcp.Tool{Name: "derivar_requisito", Description: "Registra que um requisito deriva de outro (um requisito pode derivar de vários). Recusa ciclos. Pontos opcionais; ao derivar de mais um pai, o padrão é 1."}, f.derivarRequisito)
	mcp.AddTool(s, &mcp.Tool{Name: "remover_derivacao", Description: "Desfaz a ligação de um requisito com um dos pais, para remanejá-lo (por exemplo, deixar cada pai com no máximo 5 derivados). Recusa deixar o requisito sem pai: derive-o do novo pai antes. Os pontos da ligação somem e a fatia dos irmãos que ficam é recalculada."}, f.removerDerivacao)
	mcp.AddTool(s, &mcp.Tool{Name: "definir_pontos", Description: "Triagem: dá ao requisito os pontos de importância sob um pai. Os pontos só se comparam entre irmãos: a fatia é pontos / soma dos irmãos, e o peso no total soma, sobre os pais, peso do pai × fatia. Sem pontos, volta a não triado (conta como 1)."}, f.definirPontos)
	mcp.AddTool(s, &mcp.Tool{Name: "marcar_obsoleto", Description: "Marca um requisito como obsoleto, com o motivo (nada é apagado): ele deixa de limitar o estado dos pais e de pesar entre os irmãos, sai da busca e da árvore padrão, e as tarefas abertas dele ficam sinalizadas para decisão. Com reativar, desfaz (marcado por engano)."}, f.marcarObsoleto)
	mcp.AddTool(s, &mcp.Tool{Name: "vincular_requisito", Description: "Registra que uma tarefa tenta atender um requisito."}, f.vincularRequisito)
	mcp.AddTool(s, &mcp.Tool{Name: "registrar_execucao", Description: "Registra uma execução de conformidade: o requisito foi verificado e está atendido, com a evidência e a validade em dias (depois dela, a validação expira). Só registre o que você verificou de fato."}, f.registrarExecucao)
	mcp.AddTool(s, &mcp.Tool{Name: "listar_componentes", Description: "Lista os componentes (repositórios, módulos, lugares, funcionalidades…) com os requisitos e tarefas de cada um, para reaproveitar em vez de duplicar."}, f.listarComponentes)
	mcp.AddTool(s, &mcp.Tool{Name: "criar_componente", Description: "Cria um componente: qualquer coisa reaproveitável a que requisitos e tarefas se referem."}, f.criarComponente)
	mcp.AddTool(s, &mcp.Tool{Name: "vincular_componente", Description: "Liga um componente a um requisito ou a uma tarefa (informe um dos dois)."}, f.vincularComponente)
	mcp.AddTool(s, &mcp.Tool{Name: "opcoes_do_lancador", Description: descricoes["opcoes_do_lancador"]}, f.opcoesDoLancador)
	mcp.AddTool(s, &mcp.Tool{Name: "lancar_agente", Description: descricoes["lancar_agente"]}, f.lancarAgente)
	mcp.AddTool(s, &mcp.Tool{Name: "recursos_da_maquina", Description: descricoes["recursos_da_maquina"]}, f.recursosDaMaquina)
	mcp.AddTool(s, &mcp.Tool{Name: "descer_item", Description: descricoes["descer_item"]}, f.descerItem)
	mcp.AddTool(s, &mcp.Tool{Name: "agentes_ativos", Description: "Sessões de trabalho ativas agora: id, agente, tarefas e início. Para saber quem está trabalhando em quê."}, f.agentesAtivos)
	mcp.AddTool(s, &mcp.Tool{Name: "listar_templates", Description: "Tarefas pré-moldadas (templates): id, título, organização, periodicidade, se está devida e a instância aberta."}, f.listarTemplates)
	mcp.AddTool(s, &mcp.Tool{Name: "obter_template", Description: "Obtém uma pré-moldada inteira: descrição (as instruções que cada instância recebe), requisitos, periodicidade e instâncias. Leia antes de alterar_template."}, f.obterTemplate)
	mcp.AddTool(s, &mcp.Tool{Name: "criar_template", Description: "Cria uma pré-moldada: título, organização, descrição (as instruções que cada instância recebe), periodicidade em dias (omitida: sob demanda) e requisitos."}, f.criarTemplate)
	mcp.AddTool(s, &mcp.Tool{Name: "alterar_template", Description: "Altera uma pré-moldada; só os campos informados mudam. A descrição e os requisitos substituem os atuais por inteiro (leia antes com obter_template). Periodicidade 0 torna sob demanda. As instâncias já criadas não mudam."}, f.alterarTemplate)
	mcp.AddTool(s, &mcp.Tool{Name: "instanciar_template", Description: "Cria uma tarefa (a fazer) a partir de uma pré-moldada, com o contexto desta vez no topo da descrição e os requisitos dela. Não sobe agente: para isso, lancar_agente na tarefa criada."}, f.instanciarTemplate)
	mcp.AddTool(s, &mcp.Tool{Name: "listar_origens", Description: "Lista as origens de requisitos (pessoas e documentos), para reaproveitar em vez de duplicar."}, f.listarOrigens)
	mcp.AddTool(s, &mcp.Tool{Name: "criar_origem", Description: "Cria uma origem de requisitos: uma pessoa (quem pede) ou um documento (lei, norma, contrato)."}, f.criarOrigem)
	mcp.AddTool(s, &mcp.Tool{Name: "criar_lembrete", Description: descricoes["criar_lembrete"]}, f.criarLembrete)
	mcp.AddTool(s, &mcp.Tool{Name: "proximos_lembretes", Description: descricoes["proximos_lembretes"]}, f.proximosLembretes)
	mcp.AddTool(s, &mcp.Tool{Name: "adiar_lembrete", Description: descricoes["adiar_lembrete"]}, f.adiarLembrete)
	mcp.AddTool(s, &mcp.Tool{Name: "alterar_lembrete", Description: descricoes["alterar_lembrete"]}, f.alterarLembrete)
	mcp.AddTool(s, &mcp.Tool{Name: "confirmar_lembrete", Description: descricoes["confirmar_lembrete"]}, f.confirmarLembrete)
	mcp.AddTool(s, &mcp.Tool{Name: "cancelar_lembrete", Description: descricoes["cancelar_lembrete"]}, f.cancelarLembrete)
	mcp.AddTool(s, &mcp.Tool{Name: "lembretes_recorrentes", Description: descricoes["lembretes_recorrentes"]}, f.lembretesRecorrentes)
	mcp.AddTool(s, &mcp.Tool{Name: "aguardar_resposta", Description: "Avisa que a sessão deste chat entregou ou está bloqueada e espera o usuário (aprovação, decisão, informação). Aparece nas pendências até retomar_trabalho ou o encerramento. Chame ANTES de escrever a mensagem ao usuário: a mensagem completa (resultado, perguntas, alternativas) vem depois desta chamada, como a última coisa do turno, pois o texto escrito antes de uma ferramenta fica recolhido e o usuário não o vê."}, f.aguardarResposta)
	mcp.AddTool(s, &mcp.Tool{Name: "retomar_trabalho", Description: "Tira a sessão deste chat da espera: o usuário respondeu e o trabalho continuou."}, f.retomarTrabalho)
	mcp.AddTool(s, &mcp.Tool{Name: "voz_panorama", Description: "rex voz. As sessões ativas, cada uma com o que o agente faz agora (trabalhando, ocioso, pedindo_permissao, sem_agente), o que pediu ao usuário (aguardando), quantas novidades ele não ouviu e o começo do último texto do agente; a tela e o texto inteiro vêm em voz_situacao. Responde \"quais sessões esperam meu input?\" numa chamada; não marca nada como ouvido."}, f.vozPanorama)
	mcp.AddTool(s, &mcp.Tool{Name: "voz_situacao", Description: "rex voz. Uma sessão (S-0001, ou a sessão ativa da tarefa T-0001): o que o agente faz agora e as novidades da conversa dele que o usuário ainda não ouviu. Só leitura: nada fica como ouvido (isso é do conector do app do Claude). esperar_segundos segura até o agente responder ou parar."}, f.vozSituacao)
	mcp.AddTool(s, &mcp.Tool{Name: "enviar_a_sessao", Description: "Manda uma mensagem deste chat ao agente de outra sessão, para perguntar ou para responder. Ela chega identificada por esta sessão e com a instrução de responder com enviar_a_sessao para cá: a resposta entra neste chat como mensagem nova (não consulte voz_situacao nem leia o tmux dela para esperá-la). Com o agente trabalhando, entra na fila dele. Recusa quando ele espera uma escolha do usuário na tela. Quando receber \"[rex · de S-… ]\", responda por aqui para essa sessão."}, f.enviarASessao)
	mcp.AddTool(s, &mcp.Tool{Name: "voz_enviar", Description: "rex voz. Escreve a frase do usuário no agente da sessão, como pedido N; com o agente trabalhando, entra na fila dele. Recusa quando ele espera uma escolha na tela (use voz_tecla). Para uma sessão falar com outra, enviar_a_sessao."}, f.vozEnviar)
	mcp.AddTool(s, &mcp.Tool{Name: "voz_tecla", Description: "rex voz. Aperta, no agente da sessão, a opção que o usuário escolheu numa tela de permissão (1 a 4, Enter) ou Escape para interromper o agente."}, f.vozTecla)
	mcp.AddTool(s, &mcp.Tool{Name: "listar_eventos", Description: "Lista o log de eventos, opcionalmente de uma entidade (T-0001, S-0001)."}, f.listarEventos)
	return s
}

// descricoes são as das ferramentas que os dois servidores (o do agente e o conector) oferecem.
var descricoes = map[string]string{
	"obter_tarefa":          "Obtém uma tarefa, incluindo o resumo para retomar e a sessão ativa.",
	"consultar_tarefas":     "Tarefas por status (um ou mais), organização, componente ou requisito; exige ao menos um filtro. Só id, título, status, organização, sessão ativa e o que ela espera do usuário, da atualizada mais recente à mais antiga, até o limite (padrão 20, máximo 50); total diz quantas casaram e fora, quantas não vieram. Ex.: \"o que está em validação?\" é status [em_validacao]; \"o que tenho da Yes a fazer?\" é status [a_fazer] e organização Yes.",
	"criar_tarefa":          "Cria uma tarefa, já ligada aos requisitos e componentes informados. regras (opcional): regras contínuas, que o agente lançado para ela recebe a cada mensagem e depois de cada compactação, acima do chat; curtas, e {hash:/caminho} mostra se um arquivo mudou.",
	"opcoes_do_lancador":    "Modelos e esforços que o lançador de agentes aceita, e os padrões.",
	"lancar_agente":         "Sobe um agente novo (outro chat, em tmux) para trabalhar numa tarefa: põe a tarefa em andamento e abre a sessão de trabalho dele. Para delegar; nunca para a tarefa deste chat. Recusa tarefa com sessão ativa. Para parar o agente depois, mude o status da tarefa (alterar_tarefa). Antes de subir, mede a máquina: com menos RAM disponível que o mínimo, recusa com a medição (o que ocupa e as sessões que esperam o usuário há mais tempo); diga isso a ele e só repita com forcar se ele mandar abrir assim mesmo.",
	"descer_item":           "Desce um item de recursos_da_maquina (como um app, um ambiente docker ou a sessão de um agente) para liberar memória: pausa a tarefa dele, cujo agente encerra e leva os filhos junto, ou roda o comando de fechar. Só com o sim do usuário para aquele item, e nunca para fechar algo que outro agente esteja usando: a recusa (lock com dono, por exemplo) é a resposta, diga-a a ele. Subir não tem ferramenta: é lancar_agente ou o jeito de sempre de cada coisa.",
	"encerrar_sessao_orfa":  "Encerra a sessão de trabalho que continua ativa sem agente vivo (depois de um reboot, por exemplo), para a tarefa poder ganhar outra: depois, lancar_agente. O rex confere o tmux e os processos do chat e recusa se não puder provar que o agente morreu; a recusa é a resposta, nunca a contorne. O resumo da tarefa ganha um aviso com o journal da sessão e mantém o que tinha; o status da tarefa não muda. sem_agente em voz_panorama só diz que não há tmux, não que está órfã.",
	"recursos_da_maquina":   "Memória e CPU da máquina dos agentes, medidas agora (~2 s): RAM disponível e o mínimo para lançar agente, sessões do Claude Code abertas (com a RAM de cada uma e o que esperam do usuário), os itens que se pode descer (descer_item) com o que cada um libera, containers do docker por projeto e os 15 maiores processos por RAM e por CPU (nome e pid). resumo traz o essencial em poucas linhas. Para \"cabe mais um agente?\", \"o que está pesando?\" ou um processo preso consumindo CPU.",
	"criar_lembrete":        "Agenda um lembrete para o usuário, solto ou ligado a uma tarefa ou requisito. A precisão é obrigatória e vem do que o usuário disse: hora só quando ele deu data e hora explícitas (\"às 14h\", \"9:30\"); turno para \"de manhã\", \"no almoço\", \"à tarde\", \"à noite\"; dia para \"amanhã\", \"sexta\", \"dia 30\" sem hora; semana para \"semana que vem\", \"na semana do dia 12\" (vence na sexta às 18h; pedida no sábado ou domingo, é a semana seguinte); fim_de_semana para \"no fim de semana\", \"sábado ou domingo\" (sábado e domingo); mes para \"em abril\", \"mês que vem\" (vence no último dia útil às 18h). Nunca invente uma hora: fora de hora, mande qualquer hora dentro da janela e o rex a troca pelo início dela e grava o fim (devolvido em fim). fim só quando o usuário pedir outro prazo que o padrão. Só hora toca alarme; turno, dia, semana, fim de semana e mês são avisados em lote, sem som. Na precisão hora, aviso_max é o grau: 1 só a ilha do iPhone, 2 sem som (padrão: ilha, notificação silenciosa e lâmpada), 3 com som (também alarme 5 min antes); 3 só quando o usuário pedir som. Se o retorno trouxer alerta (alarme com som entre 23h e 7h), repasse-o ao usuário. Preencha curto com a palavra-chave do compromisso (até 10 caracteres, como ballet ou dentista): é o que cabe na ilha do iPhone. Para \"todo dia 1º\", \"toda segunda\", \"todo ano\", recorrencia (diaria, semanal, mensal ou anual, com intervalo para \"a cada 2 semanas\"): quando é a primeira ocorrência, e cada uma é um lembrete comum; a próxima sai sozinha quando a atual dispara ou é confirmada.",
	"proximos_lembretes":    "Lembretes que pedem atenção: os disparados e os que começam ou vencem nas próximas horas (padrão 24; \"próximos 3 dias\" é 72, máximo 168), com a hora de agora (agora) e o fim do período (ate). Cada um traz a organização, quando (início da janela), fim (fim da janela, gravado ao salvar; ausente na precisão hora), vence (o fim, ou a hora na precisão hora), vence_no_periodo e situacao. \"O que vence hoje / até amanhã / nos próximos N dias\" são os de situacao vencido mais todos os de vence_no_periodo, de qualquer precisão (hora, turno, dia, semana, fim de semana, mês): liste todos. A lista vem nesta ordem: vencido (a janela acabou sem confirmação: é o atrasado), os que vencem no período (por vence), os na_janela que vencem depois do período e os futuros. Disparado não é vencido: o status disparado só diz que o aviso saiu. As janelas disparam no início (dia às 8h, semana na segunda às 8h, fim de semana no sábado às 8h, mês no dia 1 às 8h) e valem até o fim: dia até a meia-noite, semana até sexta às 18h, fim de semana até domingo à meia-noite, mês até o último dia útil às 18h. Na precisão hora não há janela: vencido assim que a hora passa.",
	"adiar_lembrete":        "Reagenda um lembrete: N minutos depois da hora marcada (do agora, se ela já passou; adiar 15 min o das 19:00 dá 19:15, nunca antecipa), uma hora exata (RFC 3339), ou para o próximo turno ou amanhã (sem alarme). Para pedidos em lote (\"os de ontem, joga para amanhã\"), adie só os de situacao vencido em proximos_lembretes. Lembrete de semana, fim de semana ou mês com a janela ainda aberta é recusado, porque ainda vale: só com mesmo_na_janela, quando o usuário pediu aquele lembrete pelo nome.",
	"alterar_lembrete":      "Corrige texto, palavra-chave (curto), hora, precisão, grau de aviso (aviso_max: 1 só a ilha, 2 sem som, 3 com som; se o retorno trouxer alerta, repasse-o), fim da janela, organização, ligações ou recorrência de um lembrete, mantendo o id: nunca cancele e recrie para isso. Só os campos informados mudam; tarefa ou requisito vazio remove a ligação; recorrencia torna recorrente (ou muda), vazia torna avulso. Num recorrente, a mudança vale para ele e as ocorrências que ele ainda gerar: se a próxima já existe (seguinte), altere a próxima, que lembretes_recorrentes mostra. Confirmado ou cancelado não muda.",
	"confirmar_lembrete":    "Marca o lembrete como visto: ele para de pedir atenção. Só quando o usuário disser que viu ou fez.",
	"cancelar_lembrete":     "Cancela um lembrete que não vale mais. Só quando o usuário disser que não vale mais; para mudar texto, hora ou ligações, alterar_lembrete. Num recorrente, encerra a série (cancele a ocorrência que lembretes_recorrentes mostra); para pular só uma ocorrência, confirme-a.",
	"lembretes_recorrentes": "As séries de lembretes recorrentes em andamento, uma por série: a ocorrência mais recente (a que gera as seguintes), com recorrencia, intervalo, serie (o primeiro lembrete) e quando. É nela que se altera ou cancela a série.",
}

// anotacoesDoConector dizem ao app do Claude o que cada ferramenta faz, para ele não pedir
// confirmação a cada leitura.
var anotacoesDoConector = map[string]*mcp.ToolAnnotations{
	"obter_tarefa":          {ReadOnlyHint: true, Title: "Ver uma tarefa"},
	"consultar_tarefas":     {ReadOnlyHint: true, Title: "Consultar tarefas"},
	"criar_tarefa":          {DestructiveHint: ptr(false), Title: "Criar tarefa"},
	"opcoes_do_lancador":    {ReadOnlyHint: true, Title: "Modelos e esforços do lançador"},
	"lancar_agente":         {DestructiveHint: ptr(false), Title: "Abrir sessão de trabalho"},
	"recursos_da_maquina":   {ReadOnlyHint: true, Title: "Memória e CPU da máquina"},
	"descer_item":           {DestructiveHint: ptr(true), Title: "Fechar algo para liberar memória"},
	"encerrar_sessao_orfa":  {DestructiveHint: ptr(true), Title: "Encerrar sessão sem agente vivo"},
	"criar_lembrete":        {DestructiveHint: ptr(false), Title: "Criar lembrete"},
	"proximos_lembretes":    {ReadOnlyHint: true, Title: "Próximos lembretes"},
	"adiar_lembrete":        {DestructiveHint: ptr(false), Title: "Adiar lembrete"},
	"alterar_lembrete":      {DestructiveHint: ptr(false), IdempotentHint: true, Title: "Alterar lembrete"},
	"confirmar_lembrete":    {DestructiveHint: ptr(false), IdempotentHint: true, Title: "Confirmar lembrete"},
	"cancelar_lembrete":     {DestructiveHint: ptr(true), IdempotentHint: true, Title: "Cancelar lembrete"},
	"lembretes_recorrentes": {ReadOnlyHint: true, Title: "Lembretes recorrentes"},
}

func doConector(nome string) *mcp.Tool {
	return &mcp.Tool{Name: nome, Description: descricoes[nome], Annotations: anotacoesDoConector[nome]}
}

// instrucoesDoConector valem em toda instalação; o complemento de cada uma vem do login.json.
const instrucoesDoConector = "Sessões de trabalho dos agentes de IA do usuário no rex, quase sempre usadas por voz. " +
	"\"Quais sessões esperam meu input?\": voz_panorama; esperam as com aguardando, as em pedindo_permissao e as ociosas com nao_ouvidas. " +
	"\"O que a do deploy disse?\": voz_situacao e resuma as novidades. \"Diz pra ela…\": voz_enviar com a frase como ele disse, " +
	"depois voz_situacao com esperar_segundos 12 para contar a resposta. " +
	"Lembretes você mesmo gerencia (proximos_lembretes, criar_lembrete, alterar_lembrete, adiar_lembrete, confirmar_lembrete, cancelar_lembrete, lembretes_recorrentes): " +
	"\"o que tenho amanhã?\" é proximos_lembretes com horas 48, \"esta semana\" 168; \"o que vence nos próximos 3 dias\" é horas 72 e a resposta são todos os vencidos e os de vence_no_periodo, de qualquer precisão; a precisão sai das palavras dele, nunca invente uma hora; " +
	"para criar, calcule o quando a partir do agora de proximos_lembretes; depois de criar ou alterar, diga o que ficou gravado (o rex põe a hora no início da janela). " +
	"Disparado não é vencido: atrasado é só o de situacao vencido; o de dia disparado hoje às 8h é para hoje e os de semana e mês disparam na segunda ou no dia 1 e valem até sexta às 18h ou o último dia útil do mês às 18h (na_janela), então \"os atrasados\" ou \"os de ontem\" nunca os incluem. " +
	"Sessão de trabalho nova: criar_tarefa (título, organização, descrição com o pedido nas palavras dele, status a_fazer) " +
	"e lancar_agente nela, com o nome curto do assunto. Se lancar_agente recusar por pouca memória, diga quanto há e o que ocupa, em uma frase, e pergunte \"abro assim mesmo?\"; só com o sim dele, lancar_agente de novo com forcar. " +
	"Para liberar memória, descer_item fecha um item aberto de recursos_da_maquina; pergunte antes (\"fecho o docker?\") e só desça com o sim. " +
	"Tarefa presa em sessão sem agente vivo (lancar_agente recusa dizendo que ela já tem sessão ativa): encerrar_sessao_orfa e lancar_agente de novo; se ela recusar, diga o motivo e pare. " +
	"Consultas de tarefa: consultar_tarefas e obter_tarefa." +
	"Na fala: curto, sem ids (chame cada sessão pelo nome curto lido como palavras), números por extenso. " +
	"Antes de voz_tecla, leia a tela (voz_situacao), diga as opções e aperte só a que ele escolher. " +
	"voz_panorama é leve (começo do último texto); o detalhe de uma sessão vem em voz_situacao."

// ServidorDoConector monta o servidor MCP do conector personalizado do Claude (/mcp, atrás de
// OAuth), para o app do Claude, no modo de voz, ser o rex voz: ver as
// sessões, ouvir o que disseram, mandar pedidos e responder às telas de permissão.
func (f *Ferramentas) ServidorDoConector(daInstalacao string) *mcp.Server {
	instrucoes := instrucoesDoConector
	if daInstalacao != "" {
		instrucoes += " " + daInstalacao
	}
	s := mcp.NewServer(&mcp.Implementation{Name: "rex", Version: "0.1.0"}, &mcp.ServerOptions{
		Instructions: instrucoes,
	})
	mcp.AddTool(s, &mcp.Tool{
		Name:        "voz_panorama",
		Description: "As sessões de trabalho ativas no rex, cada uma com o que o agente faz agora (trabalhando, ocioso, pedindo_permissao, sem_agente), o que pediu ao usuário (aguardando), quantas novidades ele não ouviu e o começo do último texto do agente; a tela e o texto inteiro vêm em voz_situacao. Responde \"quais sessões esperam meu input?\" numa chamada. Só leitura.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, Title: "Panorama das sessões"},
	}, f.vozPanorama)
	mcp.AddTool(s, &mcp.Tool{
		Name:        "voz_situacao",
		Description: "Uma sessão (S-0001, ou a sessão ativa da tarefa T-0001): o que o agente faz agora e as novidades da conversa dele que o usuário ainda não ouviu, que ficam como ouvidas: resuma-as na resposta. esperar_segundos segura até o agente responder ou parar.",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: ptr(false), Title: "Situação de uma sessão"},
	}, f.vozSituacao)
	mcp.AddTool(s, &mcp.Tool{
		Name:        "voz_enviar",
		Description: "Escreve a frase do usuário no agente da sessão, como pedido N; com o agente trabalhando, entra na fila dele. Recusa quando ele espera uma escolha na tela (use voz_tecla).",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: ptr(false), Title: "Mandar pedido a uma sessão"},
	}, f.vozEnviar)
	mcp.AddTool(s, &mcp.Tool{
		Name:        "voz_tecla",
		Description: "Aperta, no agente da sessão, a opção que o usuário escolheu numa tela de permissão (1 a 4, Enter) ou Escape para interromper o agente. Só depois de ele dizer qual.",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: ptr(true), Title: "Responder tela de permissão"},
	}, f.vozTecla)
	// Lembretes e sessões novas o conector resolve sozinho: mandar ao agente global custa um turno
	// dele (~20 s). O autor é "local", como no frontend, então lancar_agente aciona o lançador.
	mcp.AddTool(s, doConector("proximos_lembretes"), f.proximosLembretes)
	mcp.AddTool(s, doConector("criar_lembrete"), f.criarLembrete)
	mcp.AddTool(s, doConector("alterar_lembrete"), f.alterarLembrete)
	mcp.AddTool(s, doConector("adiar_lembrete"), f.adiarLembrete)
	mcp.AddTool(s, doConector("confirmar_lembrete"), f.confirmarLembrete)
	mcp.AddTool(s, doConector("cancelar_lembrete"), f.cancelarLembrete)
	mcp.AddTool(s, doConector("lembretes_recorrentes"), f.lembretesRecorrentes)
	mcp.AddTool(s, doConector("consultar_tarefas"), f.consultarTarefas)
	mcp.AddTool(s, doConector("obter_tarefa"), f.obterTarefa)
	mcp.AddTool(s, doConector("criar_tarefa"), f.criarTarefa)
	mcp.AddTool(s, doConector("opcoes_do_lancador"), f.opcoesDoLancador)
	mcp.AddTool(s, doConector("lancar_agente"), f.lancarAgente)
	mcp.AddTool(s, doConector("encerrar_sessao_orfa"), f.encerrarSessaoOrfa)
	mcp.AddTool(s, doConector("recursos_da_maquina"), f.recursosDaMaquina)
	mcp.AddTool(s, doConector("descer_item"), f.descerItem)
	return s
}

func ptr[T any](v T) *T { return &v }

// autorizar acrescenta o token da sessão aberta, se houver, para atribuir a escrita a ela.
func (f *Ferramentas) autorizar(ctx context.Context, req *http.Request) error {
	f.adotar(ctx)
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.token != "" {
		req.Header.Set("Authorization", "Bearer "+f.token)
	}
	return nil
}

// variavel lê REX_<nome> do ambiente e, na falta, REQUERIAL_<nome>, o nome de quando o app se
// chamava requerial (agentes subidos antes da renomeação). O legado sai quando não restar nenhum deles.
func (f *Ferramentas) variavel(nome string) string {
	if v := f.ambiente("REX_" + nome); v != "" {
		return v
	}
	return f.ambiente("REQUERIAL_" + nome)
}

// adotar assume a sessão que o lançador abriu para este agente, se houver, e cria a pasta do journal
// dela. Roda uma vez, na primeira ferramenta que precisa da sessão.
func (f *Ferramentas) adotar(ctx context.Context) {
	f.mu.Lock()
	if f.conferida || f.sessao != "" {
		f.mu.Unlock()
		return
	}
	f.conferida = true
	id, token := f.variavel("SESSAO"), f.variavel("TOKEN")
	if id == "" || token == "" {
		f.mu.Unlock()
		return
	}
	f.sessao, f.token, f.adotada = id, token, true
	f.mu.Unlock()
	if f.journals == "" {
		return
	}
	var x api.Sessao
	resp, err := f.cliente.ObterSessao(ctx, id)
	if err := decodificar(resp, err, &x); err != nil || x.Journal != nil {
		return
	}
	if _, err := f.criarJournal(ctx, x, x.Servidor); err != nil {
		log.Printf("criar o journal da sessão %s: %v", id, err)
	}
}

// sessaoAberta devolve a sessão deste processo ou um erro que diz o que fazer.
func (f *Ferramentas) sessaoAberta() (string, error) {
	f.adotar(context.Background())
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.sessao == "" {
		return "", errors.New("não há sessão aberta neste chat; chame iniciar_sessao primeiro")
	}
	return f.sessao, nil
}

func (f *Ferramentas) guardar(criada api.SessaoCriada) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sessao, f.token = criada.Sessao.Id, criada.Token
}

// decodificar lê a resposta da API: o corpo em destino, ou a mensagem de erro dela.
func decodificar(resp *http.Response, err error, destino any) error {
	if err != nil {
		return fmt.Errorf("chamar a API: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		var e api.Erro
		if json.NewDecoder(resp.Body).Decode(&e) == nil && e.Mensagem != "" {
			return errors.New(e.Mensagem)
		}
		return fmt.Errorf("a API respondeu %s", resp.Status)
	}
	return json.NewDecoder(resp.Body).Decode(destino)
}

type Id struct {
	Id string `json:"id" jsonschema:"identificador, como T-0001"`
}

type ConsultaDeTarefas struct {
	Status      []string `json:"status,omitempty" jsonschema:"um ou mais de a_fazer, em_andamento, pausada, bloqueada, em_validacao, concluida, cancelada"`
	Organizacao string   `json:"organizacao,omitempty" jsonschema:"uma das organizações da instalação"`
	Componente  string   `json:"componente,omitempty" jsonschema:"só deste componente, como C-0001"`
	Requisito   string   `json:"requisito,omitempty" jsonschema:"só as que tentam atender este requisito, como R-0001"`
	Limite      int      `json:"limite,omitempty" jsonschema:"quantas no máximo; padrão 20, máximo 50"`
}

type Sessoes struct {
	Sessoes []api.Sessao `json:"sessoes"`
}

type AlteracaoTarefa struct {
	Id string `json:"id" jsonschema:"identificador da tarefa, como T-0001"`
	api.AlteracaoTarefa
}

type NovaSessao struct {
	Modelo   string   `json:"modelo" jsonschema:"provider e modelo, sem o esforço, como 'Claude Opus 5.5'"`
	Esforco  *string  `json:"esforco,omitempty" jsonschema:"esforço de raciocínio (low, medium, high, xhigh, max); padrão: o informado pelo cliente do agente"`
	Chat     *string  `json:"chat,omitempty" jsonschema:"identificador do chat; padrão: o informado pelo cliente do agente"`
	Servidor *string  `json:"servidor,omitempty" jsonschema:"máquina onde a sessão roda; padrão: o nome desta máquina"`
	Journal  *string  `json:"journal,omitempty" jsonschema:"localizador do journal: <maquina>:<caminho>"`
	Tarefas  []string `json:"tarefas,omitempty" jsonschema:"tarefas em que a sessão vai trabalhar; pode ficar vazio e ser vinculado depois. Padrão: a tarefa em REX_TAREFA, se o lançador definiu"`
}

type Repasse struct {
	Modelo   string  `json:"modelo" jsonschema:"provider e modelo do agente novo, como 'Claude Fable 5.1'"`
	Esforco  string  `json:"esforco" jsonschema:"esforço do agente novo (low, medium, high, xhigh, max)"`
	Servidor *string `json:"servidor,omitempty" jsonschema:"padrão: o da sessão anterior"`
}

// agente monta o nome imutável do agente: provider, modelo e esforço, como "Claude Opus 5.5 Medium".
// Sem esforço explícito, usa o que o cliente do agente informou ao processo MCP.
func (f *Ferramentas) agente(modelo string, esforco *string) (string, error) {
	modelo = strings.TrimSpace(modelo)
	if modelo == "" {
		return "", errors.New("informe o modelo, com o provider na frente, como 'Claude Opus 5.5'")
	}
	nivel := ""
	if esforco != nil {
		nivel = strings.TrimSpace(*esforco)
	}
	if nivel == "" {
		nivel = f.ambiente("CLAUDE_EFFORT")
	}
	if nivel == "" {
		return "", errors.New("o esforço não foi informado e o cliente do agente não o forneceu; pergunte ao usuário e passe em 'esforco'")
	}
	return api.NomeDoAgente(modelo, nivel), nil
}

func (f *Ferramentas) chatAtual(informado *string) *string {
	if informado != nil && *informado != "" {
		return informado
	}
	if id := f.ambiente("CLAUDE_CODE_SESSION_ID"); id != "" {
		return &id
	}
	return nil
}

type Vazio struct{}

type FiltroEventos struct {
	Entidade *string `json:"entidade,omitempty" jsonschema:"T-0001, S-0001 etc."`
}

type Eventos struct {
	Eventos []api.Evento `json:"eventos"`
}

func (f *Ferramentas) obterTarefa(ctx context.Context, _ *mcp.CallToolRequest, in Id) (*mcp.CallToolResult, api.Tarefa, error) {
	var out api.Tarefa
	resp, err := f.cliente.ObterTarefa(ctx, in.Id)
	return nil, out, decodificar(resp, err, &out)
}

func (f *Ferramentas) consultarTarefas(ctx context.Context, _ *mcp.CallToolRequest, in ConsultaDeTarefas) (*mcp.CallToolResult, api.ConsultaDeTarefas, error) {
	var out api.ConsultaDeTarefas
	params := api.ConsultarTarefasParams{Status: opcional(strings.Join(in.Status, ",")), Organizacao: opcional(in.Organizacao),
		Componente: opcional(in.Componente), Requisito: opcional(in.Requisito)}
	if in.Limite > 0 {
		params.Limite = &in.Limite
	}
	resp, err := f.cliente.ConsultarTarefas(ctx, &params)
	return nil, out, decodificar(resp, err, &out)
}

func (f *Ferramentas) criarTarefa(ctx context.Context, _ *mcp.CallToolRequest, in api.NovaTarefa) (*mcp.CallToolResult, api.Tarefa, error) {
	var out api.Tarefa
	resp, err := f.cliente.CriarTarefa(ctx, in, f.autorizar)
	return nil, out, decodificar(resp, err, &out)
}

func (f *Ferramentas) alterarTarefa(ctx context.Context, _ *mcp.CallToolRequest, in AlteracaoTarefa) (*mcp.CallToolResult, api.Tarefa, error) {
	var out api.Tarefa
	resp, err := f.cliente.AlterarTarefa(ctx, in.Id, in.AlteracaoTarefa, f.autorizar)
	return nil, out, decodificar(resp, err, &out)
}

func (f *Ferramentas) historicoDaTarefa(ctx context.Context, _ *mcp.CallToolRequest, in Id) (*mcp.CallToolResult, Sessoes, error) {
	var out Sessoes
	resp, err := f.cliente.ListarSessoesDaTarefa(ctx, in.Id)
	return nil, out, decodificar(resp, err, &out.Sessoes)
}

func (f *Ferramentas) iniciarSessao(ctx context.Context, _ *mcp.CallToolRequest, in NovaSessao) (*mcp.CallToolResult, api.Sessao, error) {
	f.adotar(ctx)
	f.mu.Lock()
	adotada, id := f.adotada, f.sessao
	f.mu.Unlock()
	if adotada {
		// O lançador já abriu a sessão deste agente: é ela.
		var x api.Sessao
		resp, err := f.cliente.ObterSessao(ctx, id)
		return nil, x, decodificar(resp, err, &x)
	}
	if atual, err := f.sessaoAberta(); err == nil {
		return nil, api.Sessao{}, fmt.Errorf("este chat já tem a sessão %s aberta; use vincular_tarefa ou encerre-a antes", atual)
	}
	agente, err := f.agente(in.Modelo, in.Esforco)
	if err != nil {
		return nil, api.Sessao{}, err
	}
	servidor, _ := os.Hostname()
	if in.Servidor != nil && *in.Servidor != "" {
		servidor = *in.Servidor
	}
	tarefas := in.Tarefas
	if len(tarefas) == 0 {
		if t := f.variavel("TAREFA"); t != "" {
			tarefas = []string{t}
		}
	}
	var criada api.SessaoCriada
	resp, err := f.cliente.CriarSessao(ctx, api.NovaSessao{
		Agente: agente, TipoAgente: api.Ia, Chat: f.chatAtual(in.Chat), Servidor: servidor, Journal: in.Journal, Tarefas: tarefas,
	})
	if err := decodificar(resp, err, &criada); err != nil {
		return nil, api.Sessao{}, err
	}
	f.guardar(criada)
	if in.Journal == nil && f.journals != "" {
		sessao, err := f.criarJournal(ctx, criada.Sessao, servidor)
		if err != nil {
			return nil, criada.Sessao, fmt.Errorf("sessão %s aberta, mas a pasta do journal falhou: %w", criada.Sessao.Id, err)
		}
		return nil, sessao, nil
	}
	return nil, criada.Sessao, nil
}

// criarJournal cria <journals>/<S-0001>/journal.md e registra o localizador na sessão.
func (f *Ferramentas) criarJournal(ctx context.Context, x api.Sessao, servidor string) (api.Sessao, error) {
	pasta := filepath.Join(f.journals, x.Id)
	if err := os.MkdirAll(pasta, 0o755); err != nil {
		return x, err
	}
	arquivo := filepath.Join(pasta, "journal.md")
	if _, err := os.Stat(arquivo); errors.Is(err, os.ErrNotExist) {
		cabecalho := fmt.Sprintf("# Sessão %s\n\n- Tarefas: %s\n- Agente: %s\n- Máquina: %s\n- Início: %s\n\n## Journal\n\n",
			x.Id, strings.Join(x.Tarefas, ", "), x.Agente, servidor, x.IniciadaEm.Format(time.RFC3339))
		if err := os.WriteFile(arquivo, []byte(cabecalho), 0o644); err != nil {
			return x, err
		}
	}
	journal := servidor + ":" + arquivo
	var alterada api.Sessao
	resp, err := f.cliente.AlterarSessao(ctx, x.Id, api.AlteracaoSessao{Journal: &journal}, f.autorizar)
	return alterada, decodificar(resp, err, &alterada)
}

func (f *Ferramentas) sessaoAtual(ctx context.Context, _ *mcp.CallToolRequest, _ Vazio) (*mcp.CallToolResult, api.Sessao, error) {
	id, err := f.sessaoAberta()
	if err != nil {
		return nil, api.Sessao{}, err
	}
	var out api.Sessao
	resp, err := f.cliente.ObterSessao(ctx, id)
	return nil, out, decodificar(resp, err, &out)
}

func (f *Ferramentas) vincularTarefa(ctx context.Context, _ *mcp.CallToolRequest, in api.Vinculo) (*mcp.CallToolResult, api.Sessao, error) {
	id, err := f.sessaoAberta()
	if err != nil {
		return nil, api.Sessao{}, err
	}
	var out api.Sessao
	resp, err := f.cliente.VincularTarefa(ctx, id, in, f.autorizar)
	return nil, out, decodificar(resp, err, &out)
}

func (f *Ferramentas) atualizarJournal(ctx context.Context, _ *mcp.CallToolRequest, in JournalDaSessao) (*mcp.CallToolResult, api.Sessao, error) {
	return f.alterarSessao(ctx, api.AlteracaoSessao{Journal: in.Journal, Artefatos: in.Artefatos})
}

func (f *Ferramentas) renomearSessao(ctx context.Context, _ *mcp.CallToolRequest, in NomeDaSessao) (*mcp.CallToolResult, api.Sessao, error) {
	return f.alterarSessao(ctx, api.AlteracaoSessao{Nome: &in.Nome})
}

func (f *Ferramentas) alterarSessao(ctx context.Context, in api.AlteracaoSessao) (*mcp.CallToolResult, api.Sessao, error) {
	id, err := f.sessaoAberta()
	if err != nil {
		return nil, api.Sessao{}, err
	}
	var out api.Sessao
	resp, err := f.cliente.AlterarSessao(ctx, id, in, f.autorizar)
	return nil, out, decodificar(resp, err, &out)
}

func (f *Ferramentas) encerrarSessao(ctx context.Context, _ *mcp.CallToolRequest, in api.Encerramento) (*mcp.CallToolResult, api.Sessao, error) {
	id, err := f.sessaoAberta()
	if err != nil {
		return nil, api.Sessao{}, err
	}
	var out api.Sessao
	resp, err := f.cliente.EncerrarSessao(ctx, id, in, f.autorizar)
	if err := decodificar(resp, err, &out); err != nil {
		return nil, out, err
	}
	f.guardar(api.SessaoCriada{})
	return nil, out, nil
}

type OrfaDaSessao struct {
	Sessao     string  `json:"sessao" jsonschema:"sessão órfã (S-0001) ou tarefa presa nela (T-0001)"`
	Observacao *string `json:"observacao,omitempty" jsonschema:"opcional: o que você sabe a mais sobre onde o trabalho parou; vai para o resumo da tarefa"`
}

func (f *Ferramentas) encerrarSessaoOrfa(ctx context.Context, _ *mcp.CallToolRequest, in OrfaDaSessao) (*mcp.CallToolResult, api.Sessao, error) {
	var out api.Sessao
	resp, err := f.cliente.EncerrarSessaoOrfa(ctx, in.Sessao, api.EncerramentoDeOrfa{Observacao: in.Observacao}, f.autorizar)
	return nil, out, decodificar(resp, err, &out)
}

func (f *Ferramentas) repassarSessao(ctx context.Context, _ *mcp.CallToolRequest, in Repasse) (*mcp.CallToolResult, api.Sessao, error) {
	id, err := f.sessaoAberta()
	if err != nil {
		return nil, api.Sessao{}, err
	}
	// O esforço é obrigatório aqui: o do ambiente é o do início do chat e pode estar desatualizado.
	if strings.TrimSpace(in.Esforco) == "" {
		return nil, api.Sessao{}, errors.New("informe o esforço do agente novo em 'esforco'")
	}
	agente, err := f.agente(in.Modelo, &in.Esforco)
	if err != nil {
		return nil, api.Sessao{}, err
	}
	var criada api.SessaoCriada
	resp, err := f.cliente.RepassarSessao(ctx, id, api.Repasse{Agente: agente, TipoAgente: api.Ia, Servidor: in.Servidor}, f.autorizar)
	if err := decodificar(resp, err, &criada); err != nil {
		return nil, api.Sessao{}, err
	}
	f.guardar(criada)
	return nil, criada.Sessao, nil
}

func (f *Ferramentas) listarEventos(ctx context.Context, _ *mcp.CallToolRequest, in FiltroEventos) (*mcp.CallToolResult, Eventos, error) {
	var out Eventos
	resp, err := f.cliente.ListarEventos(ctx, &api.ListarEventosParams{Entidade: in.Entidade})
	return nil, out, decodificar(resp, err, &out.Eventos)
}

type AlteracaoRequisito struct {
	Id string `json:"id" jsonschema:"identificador do requisito, como R-0001"`
	api.AlteracaoRequisito
}

type Derivacao struct {
	Id     string `json:"id" jsonschema:"requisito que deriva, como R-0002"`
	Pai    string `json:"pai" jsonschema:"requisito do qual ele deriva, como R-0001"`
	Pontos *int   `json:"pontos,omitempty" jsonschema:"pontos de importância sob este pai (mínimo 1)"`
}

type RemocaoDeDerivacao struct {
	Id  string `json:"id" jsonschema:"requisito que deixa de derivar, como R-0002"`
	Pai string `json:"pai" jsonschema:"pai do qual ele deixa de derivar, como R-0001"`
}

type PontosDoRequisito struct {
	Id     string `json:"id" jsonschema:"requisito, como R-0002"`
	Pai    string `json:"pai" jsonschema:"pai sob o qual valem os pontos, como R-0001"`
	Pontos *int   `json:"pontos,omitempty" jsonschema:"pontos de importância (mínimo 1); ausente volta a não triado"`
}

type VinculoRequisito struct {
	Tarefa    string `json:"tarefa" jsonschema:"tarefa, como T-0001"`
	Requisito string `json:"requisito" jsonschema:"requisito que a tarefa tenta atender, como R-0001"`
}

type NovaExecucao struct {
	Requisito string `json:"requisito" jsonschema:"requisito verificado, como R-0001"`
	api.NovaExecucao
}

type Componentes struct {
	Componentes []api.Componente `json:"componentes"`
}

type VinculoComponente struct {
	Componente string `json:"componente" jsonschema:"componente, como C-0001"`
	Requisito  string `json:"requisito,omitempty" jsonschema:"requisito, como R-0001"`
	Tarefa     string `json:"tarefa,omitempty" jsonschema:"tarefa, como T-0001"`
}

type BuscaDeRequisitos struct {
	Texto       string `json:"texto" jsonschema:"palavras a buscar"`
	Organizacao string `json:"organizacao,omitempty" jsonschema:"só desta organização"`
	Componente  string `json:"componente,omitempty" jsonschema:"só deste componente, como C-0001"`
	Obsoletos   bool   `json:"incluir_obsoletos,omitempty" jsonschema:"incluir os requisitos obsoletos (por padrão ficam de fora)"`
}

type Requisitos struct {
	Requisitos []api.ResumoDeRequisito `json:"requisitos"`
}

type FiltroDaArvore struct {
	Organizacao string `json:"organizacao,omitempty" jsonschema:"organização (o zero dela); vazio é a visão geral"`
	Componente  string `json:"componente,omitempty" jsonschema:"só os requisitos deste componente e os ancestrais"`
	Obsoletos   bool   `json:"incluir_obsoletos,omitempty" jsonschema:"incluir os requisitos obsoletos, marcados [obsoleto] (por padrão ficam de fora)"`
}

type Obsolescencia struct {
	Id       string `json:"id" jsonschema:"requisito, como R-0001"`
	Motivo   string `json:"motivo,omitempty" jsonschema:"por que deixou de valer (obrigatório ao marcar)"`
	Reativar bool   `json:"reativar,omitempty" jsonschema:"desfaz a obsolescência, em vez de marcar"`
}

func seMarcado(b bool) *bool {
	if !b {
		return nil
	}
	return &b
}

func opcional(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

type Lancamento struct {
	Tarefa    string `json:"tarefa" jsonschema:"tarefa, como T-0001"`
	Instrucao string `json:"instrucao,omitempty" jsonschema:"instrução adicional para o agente; o resto ele lê da tarefa e das sessões anteriores"`
	Modelo    string `json:"modelo,omitempty" jsonschema:"um dos modelos de opcoes_do_lancador; padrão: o configurado"`
	Esforco   string `json:"esforco,omitempty" jsonschema:"um dos esforços de opcoes_do_lancador; padrão: o configurado"`
	Nome      string `json:"nome,omitempty" jsonschema:"nome curto do agente (tmux e remote-control) que diz o assunto do trabalho, como dados-privado-joao; informe sempre que souber do que se trata; sem apelido de repositório; padrão: derivado do título"`
	Forcar    bool   `json:"forcar,omitempty" jsonschema:"sobe mesmo com pouca memória; só depois de o usuário confirmar a recusa anterior"`
	NaVM      bool   `json:"na_vm,omitempty" jsonschema:"sobe o agente confinado numa VM própria, só se opcoes_do_lancador trouxer na_vm e o usuário pedir; padrão: no host"`
}

type JournalDaSessao struct {
	Journal   *string   `json:"journal,omitempty" jsonschema:"localizador do journal"`
	Artefatos *[]string `json:"artefatos,omitempty" jsonschema:"localizadores dos artefatos"`
}

type NomeDaSessao struct {
	Nome string `json:"nome" jsonschema:"nome curto que diz em poucas palavras o assunto do trabalho, como dados-privado-joao; sem verbo genérico (retomar, revisar) e sem apelido de repositório"`
}

type AgenteAtivo struct {
	Sessao     string   `json:"sessao"`
	Nome       string   `json:"nome,omitempty"`
	Agente     string   `json:"agente"`
	Tarefas    []string `json:"tarefas"`
	IniciadaEm string   `json:"iniciada_em"`
}

type AgentesAtivos struct {
	Agentes []AgenteAtivo `json:"agentes"`
}

type ResumoDeTemplate struct {
	Id                string  `json:"id"`
	Titulo            string  `json:"titulo"`
	Organizacao       string  `json:"organizacao"`
	PeriodicidadeDias *int    `json:"periodicidade_dias,omitempty"`
	Devido            bool    `json:"devido"`
	InstanciaAberta   *string `json:"instancia_aberta,omitempty"`
}

type Templates struct {
	Templates []ResumoDeTemplate `json:"templates"`
}

type IdTemplate struct {
	Template string `json:"template" jsonschema:"pré-moldada, como TP-0001"`
}

type Instancia struct {
	Template string `json:"template" jsonschema:"pré-moldada, como TP-0001"`
	Contexto string `json:"contexto,omitempty" jsonschema:"informações desta vez (link, quem pediu, o que mudou)"`
}

type NovoTemplate struct {
	Titulo            string   `json:"titulo" jsonschema:"título da pré-moldada; cada instância recebe o título e a data"`
	Organizacao       string   `json:"organizacao" jsonschema:"uma das organizações da instalação"`
	Descricao         string   `json:"descricao,omitempty" jsonschema:"instruções que cada instância recebe como descrição (markdown)"`
	PeriodicidadeDias *int     `json:"periodicidade_dias,omitempty" jsonschema:"a cada quantos dias fica devida; omitida: sob demanda"`
	Requisitos        []string `json:"requisitos,omitempty" jsonschema:"requisitos que cada instância tenta atender, como R-0001"`
}

type AlteracaoTemplate struct {
	Id                string    `json:"id" jsonschema:"pré-moldada, como TP-0001"`
	Titulo            *string   `json:"titulo,omitempty" jsonschema:"título novo"`
	Organizacao       *string   `json:"organizacao,omitempty" jsonschema:"uma das organizações da instalação"`
	Descricao         *string   `json:"descricao,omitempty" jsonschema:"descrição nova, inteira (substitui a atual)"`
	PeriodicidadeDias *int      `json:"periodicidade_dias,omitempty" jsonschema:"a cada quantos dias fica devida; 0 torna sob demanda"`
	Requisitos        *[]string `json:"requisitos,omitempty" jsonschema:"lista nova de requisitos, inteira (substitui a atual; vazia remove todos)"`
}

type Origens struct {
	Origens []api.Origem `json:"origens"`
}

func (f *Ferramentas) buscarRequisitos(ctx context.Context, _ *mcp.CallToolRequest, in BuscaDeRequisitos) (*mcp.CallToolResult, Requisitos, error) {
	var out Requisitos
	resp, err := f.cliente.BuscarRequisitos(ctx, &api.BuscarRequisitosParams{Q: in.Texto, Organizacao: opcional(in.Organizacao), Componente: opcional(in.Componente),
		IncluirObsoletos: seMarcado(in.Obsoletos)})
	return nil, out, decodificar(resp, err, &out.Requisitos)
}

func (f *Ferramentas) arvoreDeRequisitos(ctx context.Context, _ *mcp.CallToolRequest, in FiltroDaArvore) (*mcp.CallToolResult, api.ArvoreDeRequisitos, error) {
	var out api.ArvoreDeRequisitos
	resp, err := f.cliente.ArvoreDeRequisitos(ctx, &api.ArvoreDeRequisitosParams{Organizacao: opcional(in.Organizacao), Componente: opcional(in.Componente),
		IncluirObsoletos: seMarcado(in.Obsoletos)})
	return nil, out, decodificar(resp, err, &out)
}

func (f *Ferramentas) obterRequisito(ctx context.Context, _ *mcp.CallToolRequest, in Id) (*mcp.CallToolResult, api.Requisito, error) {
	var out api.Requisito
	resp, err := f.cliente.ObterRequisito(ctx, in.Id)
	return nil, out, decodificar(resp, err, &out)
}

func (f *Ferramentas) criarRequisito(ctx context.Context, _ *mcp.CallToolRequest, in api.NovoRequisito) (*mcp.CallToolResult, api.Requisito, error) {
	var out api.Requisito
	resp, err := f.cliente.CriarRequisito(ctx, in, f.autorizar)
	return nil, out, decodificar(resp, err, &out)
}

func (f *Ferramentas) alterarRequisito(ctx context.Context, _ *mcp.CallToolRequest, in AlteracaoRequisito) (*mcp.CallToolResult, api.Requisito, error) {
	var out api.Requisito
	resp, err := f.cliente.AlterarRequisito(ctx, in.Id, in.AlteracaoRequisito, f.autorizar)
	return nil, out, decodificar(resp, err, &out)
}

func (f *Ferramentas) derivarRequisito(ctx context.Context, _ *mcp.CallToolRequest, in Derivacao) (*mcp.CallToolResult, api.Requisito, error) {
	var out api.Requisito
	resp, err := f.cliente.DerivarRequisito(ctx, in.Id, api.Derivacao{Pai: in.Pai, Pontos: in.Pontos}, f.autorizar)
	return nil, out, decodificar(resp, err, &out)
}

func (f *Ferramentas) removerDerivacao(ctx context.Context, _ *mcp.CallToolRequest, in RemocaoDeDerivacao) (*mcp.CallToolResult, api.Requisito, error) {
	var out api.Requisito
	resp, err := f.cliente.DesfazerDerivacao(ctx, in.Id, in.Pai, f.autorizar)
	return nil, out, decodificar(resp, err, &out)
}

func (f *Ferramentas) definirPontos(ctx context.Context, _ *mcp.CallToolRequest, in PontosDoRequisito) (*mcp.CallToolResult, api.Requisito, error) {
	var out api.Requisito
	resp, err := f.cliente.DefinirPontos(ctx, in.Id, in.Pai, api.Pontos{Pontos: in.Pontos}, f.autorizar)
	return nil, out, decodificar(resp, err, &out)
}

func (f *Ferramentas) marcarObsoleto(ctx context.Context, _ *mcp.CallToolRequest, in Obsolescencia) (*mcp.CallToolResult, api.Requisito, error) {
	var out api.Requisito
	var resp *http.Response
	var err error
	if in.Reativar {
		resp, err = f.cliente.ReativarRequisito(ctx, in.Id, f.autorizar)
	} else {
		resp, err = f.cliente.MarcarObsoleto(ctx, in.Id, api.Obsolescencia{Motivo: in.Motivo}, f.autorizar)
	}
	return nil, out, decodificar(resp, err, &out)
}

func (f *Ferramentas) vincularRequisito(ctx context.Context, _ *mcp.CallToolRequest, in VinculoRequisito) (*mcp.CallToolResult, api.Tarefa, error) {
	var out api.Tarefa
	resp, err := f.cliente.VincularRequisito(ctx, in.Tarefa, api.VinculoRequisito{Requisito: in.Requisito}, f.autorizar)
	return nil, out, decodificar(resp, err, &out)
}

func (f *Ferramentas) registrarExecucao(ctx context.Context, _ *mcp.CallToolRequest, in NovaExecucao) (*mcp.CallToolResult, api.Execucao, error) {
	var out api.Execucao
	resp, err := f.cliente.RegistrarExecucao(ctx, in.Requisito, in.NovaExecucao, f.autorizar)
	return nil, out, decodificar(resp, err, &out)
}

func (f *Ferramentas) listarComponentes(ctx context.Context, _ *mcp.CallToolRequest, _ Vazio) (*mcp.CallToolResult, Componentes, error) {
	var out Componentes
	resp, err := f.cliente.ListarComponentes(ctx)
	return nil, out, decodificar(resp, err, &out.Componentes)
}

func (f *Ferramentas) criarComponente(ctx context.Context, _ *mcp.CallToolRequest, in api.NovoComponente) (*mcp.CallToolResult, api.Componente, error) {
	var out api.Componente
	resp, err := f.cliente.CriarComponente(ctx, in, f.autorizar)
	return nil, out, decodificar(resp, err, &out)
}

func (f *Ferramentas) vincularComponente(ctx context.Context, _ *mcp.CallToolRequest, in VinculoComponente) (*mcp.CallToolResult, Vazio, error) {
	corpo := api.VinculoComponente{Componente: in.Componente}
	switch {
	case in.Requisito != "" && in.Tarefa == "":
		resp, err := f.cliente.VincularComponenteARequisito(ctx, in.Requisito, corpo, f.autorizar)
		return nil, Vazio{}, decodificar(resp, err, &api.Requisito{})
	case in.Tarefa != "" && in.Requisito == "":
		resp, err := f.cliente.VincularComponenteATarefa(ctx, in.Tarefa, corpo, f.autorizar)
		return nil, Vazio{}, decodificar(resp, err, &api.Tarefa{})
	}
	return nil, Vazio{}, fmt.Errorf("informe o requisito ou a tarefa (só um dos dois)")
}

func (f *Ferramentas) opcoesDoLancador(ctx context.Context, _ *mcp.CallToolRequest, _ Vazio) (*mcp.CallToolResult, api.OpcoesDeLancamento, error) {
	var out api.OpcoesDeLancamento
	resp, err := f.cliente.OpcoesDoLancador(ctx)
	return nil, out, decodificar(resp, err, &out)
}

func (f *Ferramentas) lancarAgente(ctx context.Context, _ *mcp.CallToolRequest, in Lancamento) (*mcp.CallToolResult, api.Tarefa, error) {
	var out api.Tarefa
	pedido := api.PedidoDeLancamento{Instrucao: opcional(in.Instrucao), Modelo: opcional(in.Modelo),
		Esforco: opcional(in.Esforco), Nome: opcional(in.Nome)}
	if in.Forcar {
		pedido.Forcar = &in.Forcar
	}
	if in.NaVM {
		pedido.NaVm = &in.NaVM
	}
	resp, err := f.cliente.LancarAgente(ctx, in.Tarefa, pedido, f.autorizar)
	return nil, out, decodificar(resp, err, &out)
}

type DescidaDeItem struct {
	Item string `json:"item" jsonschema:"nome do item, como em recursos_da_maquina (itens)"`
}

func (f *Ferramentas) descerItem(ctx context.Context, _ *mcp.CallToolRequest, in DescidaDeItem) (*mcp.CallToolResult, api.Descida, error) {
	var out api.Descida
	resp, err := f.cliente.DescerItem(ctx, api.PedidoDeDescida{Item: in.Item}, f.autorizar)
	return nil, out, decodificar(resp, err, &out)
}

func (f *Ferramentas) recursosDaMaquina(ctx context.Context, _ *mcp.CallToolRequest, _ Vazio) (*mcp.CallToolResult, api.Recursos, error) {
	var out api.Recursos
	resp, err := f.cliente.RecursosDaMaquina(ctx)
	return nil, out, decodificar(resp, err, &out)
}

func (f *Ferramentas) agentesAtivos(ctx context.Context, _ *mcp.CallToolRequest, _ Vazio) (*mcp.CallToolResult, AgentesAtivos, error) {
	ativa := api.Ativa
	var sessoes []api.Sessao
	resp, err := f.cliente.ListarSessoes(ctx, &api.ListarSessoesParams{Status: &ativa})
	if err := decodificar(resp, err, &sessoes); err != nil {
		return nil, AgentesAtivos{}, err
	}
	out := AgentesAtivos{Agentes: []AgenteAtivo{}}
	for _, x := range sessoes {
		nome := ""
		if x.Nome != nil {
			nome = *x.Nome
		}
		out.Agentes = append(out.Agentes, AgenteAtivo{x.Id, nome, x.Agente, x.Tarefas, x.IniciadaEm.Format("2006-01-02 15:04")})
	}
	return nil, out, nil
}

func (f *Ferramentas) listarTemplates(ctx context.Context, _ *mcp.CallToolRequest, _ Vazio) (*mcp.CallToolResult, Templates, error) {
	var todos []api.Template
	resp, err := f.cliente.ListarTemplates(ctx)
	if err := decodificar(resp, err, &todos); err != nil {
		return nil, Templates{}, err
	}
	out := Templates{Templates: []ResumoDeTemplate{}}
	for _, t := range todos {
		out.Templates = append(out.Templates, ResumoDeTemplate{t.Id, t.Titulo, t.Organizacao, t.PeriodicidadeDias, t.Devido, t.InstanciaAberta})
	}
	return nil, out, nil
}

func (f *Ferramentas) instanciarTemplate(ctx context.Context, _ *mcp.CallToolRequest, in Instancia) (*mcp.CallToolResult, api.Tarefa, error) {
	var out api.Tarefa
	resp, err := f.cliente.InstanciarTemplate(ctx, in.Template, api.PedidoDeInstancia{Contexto: opcional(in.Contexto)}, f.autorizar)
	return nil, out, decodificar(resp, err, &out)
}

func (f *Ferramentas) obterTemplate(ctx context.Context, _ *mcp.CallToolRequest, in IdTemplate) (*mcp.CallToolResult, api.Template, error) {
	var out api.Template
	resp, err := f.cliente.ObterTemplate(ctx, in.Template)
	return nil, out, decodificar(resp, err, &out)
}

func (f *Ferramentas) criarTemplate(ctx context.Context, _ *mcp.CallToolRequest, in NovoTemplate) (*mcp.CallToolResult, api.Template, error) {
	var out api.Template
	novo := api.NovoTemplate{Titulo: in.Titulo, Organizacao: in.Organizacao, Descricao: opcional(in.Descricao), PeriodicidadeDias: in.PeriodicidadeDias}
	if len(in.Requisitos) > 0 {
		novo.Requisitos = &in.Requisitos
	}
	resp, err := f.cliente.CriarTemplate(ctx, novo, f.autorizar)
	return nil, out, decodificar(resp, err, &out)
}

func (f *Ferramentas) alterarTemplate(ctx context.Context, _ *mcp.CallToolRequest, in AlteracaoTemplate) (*mcp.CallToolResult, api.Template, error) {
	var out api.Template
	alteracao := api.AlteracaoTemplate{Titulo: in.Titulo, Organizacao: in.Organizacao, Descricao: in.Descricao, PeriodicidadeDias: in.PeriodicidadeDias, Requisitos: in.Requisitos}
	resp, err := f.cliente.AlterarTemplate(ctx, in.Id, alteracao, f.autorizar)
	return nil, out, decodificar(resp, err, &out)
}

func (f *Ferramentas) listarOrigens(ctx context.Context, _ *mcp.CallToolRequest, _ Vazio) (*mcp.CallToolResult, Origens, error) {
	var out Origens
	resp, err := f.cliente.ListarOrigens(ctx)
	return nil, out, decodificar(resp, err, &out.Origens)
}

func (f *Ferramentas) criarOrigem(ctx context.Context, _ *mcp.CallToolRequest, in api.NovaOrigem) (*mcp.CallToolResult, api.Origem, error) {
	var out api.Origem
	resp, err := f.cliente.CriarOrigem(ctx, in, f.autorizar)
	return nil, out, decodificar(resp, err, &out)
}

type NovoLembrete struct {
	Texto       string `json:"texto" jsonschema:"o que lembrar, como o usuário vai ler"`
	Curto       string `json:"curto,omitempty" jsonschema:"palavra-chave do lembrete, até 10 caracteres, para a ilha do iPhone (dentista, reunião, deploy); escolha a que identifica o compromisso"`
	Quando      string `json:"quando" jsonschema:"hora marcada em RFC 3339 com fuso, como 2026-10-21T09:00:00-03:00; fora de hora, uma hora dentro da janela: em turno, é ela que escolhe o turno (manhã 10:00, almoço 12:30, tarde 15:00, noite 20:00); em dia, semana, fim de semana ou mês, qualquer hora de um dia dentro dele (semana pedida no sábado ou domingo já é a seguinte)"`
	Precisao    string `json:"precisao" jsonschema:"hora (o usuário disse data e hora explícitas), turno (manhã, almoço, tarde ou noite), dia (um dia, sem hora), semana (uma semana, sem dia; vence na sexta às 18h), fim_de_semana (sábado e domingo) ou mes (um mês, sem dia; vence no último dia útil às 18h); infira da mensagem dele"`
	Fim         string `json:"fim,omitempty" jsonschema:"só se o usuário pediu outro prazo que o padrão da precisão (semana até domingo, por exemplo): fim da janela em RFC 3339 com fuso; ausente, o padrão"`
	AvisoMax    int    `json:"aviso_max,omitempty" jsonschema:"grau de aviso, só na precisão hora: 1 só a ilha do iPhone (card 30 min antes), 2 sem som (também notificação silenciosa e lâmpada 10 min antes; padrão), 3 com som (também alarme 5 min antes). Use 3 só quando o usuário pedir som ou o compromisso não puder passar; ausente, 2"`
	Organizacao string `json:"organizacao" jsonschema:"uma das organizações da instalação"`
	Tarefa      string `json:"tarefa,omitempty" jsonschema:"tarefa ligada, como T-0001"`
	Requisito   string `json:"requisito,omitempty" jsonschema:"requisito ligado, como R-0001"`
	Recorrencia string `json:"recorrencia,omitempty" jsonschema:"só para lembrete que se repete: diaria, semanal, mensal ou anual (todo dia 1º: mensal com quando no dia 1); não pode ser mais curta que a precisão"`
	Intervalo   int    `json:"intervalo,omitempty" jsonschema:"repete a cada N recorrências (a cada 2 semanas: semanal e 2); padrão 1"`
}

type ResumoDeLembrete struct {
	Id             string `json:"id"`
	Texto          string `json:"texto"`
	Curto          string `json:"curto,omitempty"`
	Organizacao    string `json:"organizacao" jsonschema:"organização do lembrete, uma das da instalação; vem sempre"`
	Quando         string `json:"quando"`
	Precisao       string `json:"precisao"`
	AvisoMax       int    `json:"aviso_max,omitempty" jsonschema:"grau de aviso, só na precisão hora: 1 só a ilha, 2 sem som, 3 com som"`
	Alerta         string `json:"alerta,omitempty" jsonschema:"só em criar e alterar: aviso para repassar ao usuário, como um alarme com som de madrugada"`
	Fim            string `json:"fim,omitempty" jsonschema:"fim da janela, gravado ao salvar; ausente na precisão hora"`
	Vence          string `json:"vence" jsonschema:"quando o lembrete vence: o fim da janela, ou a própria hora na precisão hora"`
	VenceNoPeriodo bool   `json:"vence_no_periodo,omitempty" jsonschema:"só em proximos_lembretes: vence entre agora e o fim do período pedido"`
	Situacao       string `json:"situacao" jsonschema:"vencido (a janela acabou sem confirmação: atrasado; na precisão hora, a hora passou), na_janela (a janela está aberta: para fazer no período corrente, não atrasado, mesmo disparado) ou futuro"`
	Status         string `json:"status" jsonschema:"agendado, adiado, disparado (o aviso já saiu; não quer dizer atrasado: veja situacao), confirmado ou cancelado"`
	Recorrencia    string `json:"recorrencia,omitempty" jsonschema:"diaria, semanal, mensal ou anual; ausente no avulso"`
	Intervalo      int    `json:"intervalo,omitempty"`
	Serie          string `json:"serie,omitempty" jsonschema:"primeiro lembrete da série"`
	Seguinte       string `json:"seguinte,omitempty" jsonschema:"a próxima ocorrência, quando já gerada"`
}

type Lembretes struct {
	// Agora é a hora do rex, com fuso: o conector do Claude não sabe a hora para calcular o quando.
	Agora     string             `json:"agora"`
	Ate       string             `json:"ate" jsonschema:"fim do período pedido (agora + horas)"`
	Lembretes []ResumoDeLembrete `json:"lembretes"`
}

type FiltroDeLembretes struct {
	Horas int `json:"horas,omitempty" jsonschema:"janela à frente, em horas; padrão 24"`
}

type AdiamentoDeLembrete struct {
	Id       string `json:"id" jsonschema:"lembrete, como L-0001"`
	Minutos  int    `json:"minutos,omitempty" jsonschema:"quantos minutos depois da hora marcada (ou do agora, se ela já passou)"`
	Ate      string `json:"ate,omitempty" jsonschema:"ou a nova hora, em RFC 3339 com fuso"`
	Precisao string `json:"precisao,omitempty" jsonschema:"só com ate: nova precisão desta ocorrência (turno, dia, semana, fim_de_semana ou mes); o lembrete vai para o início da janela que contém ate. Num recorrente vale só para esta ocorrência: a série segue com a dela"`
	Para     string `json:"para,omitempty" jsonschema:"ou proximo_turno (vira lembrete de turno), amanha (vira lembrete de dia) ou proxima_semana (vira lembrete de semana), contados da hora marcada (ou do agora, se ela já passou)"`
	// MesmoNaJanela libera o adiamento de um lembrete de semana ou mês que ainda vale.
	MesmoNaJanela bool `json:"mesmo_na_janela,omitempty" jsonschema:"true só quando o usuário pediu para adiar este lembrete de semana, fim de semana ou mês pelo nome, com a janela ainda aberta"`
}

type AlteracaoDeLembrete struct {
	Id          string  `json:"id" jsonschema:"lembrete, como L-0001"`
	Texto       string  `json:"texto,omitempty" jsonschema:"novo texto, como o usuário vai ler"`
	Curto       *string `json:"curto,omitempty" jsonschema:"nova palavra-chave, até 10 caracteres; vazio remove"`
	Quando      string  `json:"quando,omitempty" jsonschema:"nova hora marcada, em RFC 3339 com fuso"`
	Precisao    string  `json:"precisao,omitempty" jsonschema:"nova precisão: hora, turno, dia, semana, fim_de_semana ou mes"`
	AvisoMax    int     `json:"aviso_max,omitempty" jsonschema:"novo grau de aviso, só na precisão hora: 1 só a ilha, 2 sem som, 3 com som"`
	Fim         string  `json:"fim,omitempty" jsonschema:"novo fim da janela em RFC 3339 com fuso, só quando o usuário pediu outro prazo que o padrão; mudar quando ou precisão sem fim volta ao padrão"`
	Organizacao string  `json:"organizacao,omitempty" jsonschema:"nova organização"`
	Tarefa      *string `json:"tarefa,omitempty" jsonschema:"tarefa ligada, como T-0001; vazio remove a ligação"`
	Requisito   *string `json:"requisito,omitempty" jsonschema:"requisito ligado, como R-0001; vazio remove a ligação"`
	Recorrencia *string `json:"recorrencia,omitempty" jsonschema:"diaria, semanal, mensal ou anual torna recorrente (ancorado no quando deste lembrete); vazio torna avulso"`
	Intervalo   int     `json:"intervalo,omitempty" jsonschema:"repete a cada N recorrências"`
}

type Espera struct {
	Mensagem string `json:"mensagem" jsonschema:"o que você precisa do usuário, em uma linha"`
}

// Situações de um lembrete em relação à própria janela, na ordem em que proximos_lembretes as lista.
const (
	vencido  = "vencido"
	naJanela = "na_janela"
	futuro   = "futuro"
)

// situacao compara a janela do lembrete com agora. Na precisão hora a janela é o instante, então
// o que já passou está vencido; nas outras, quando é o início e fim o fim da janela.
func situacao(x api.Lembrete, agora time.Time) string {
	switch {
	case x.Quando.After(agora):
		return futuro
	case x.Fim != nil && x.Fim.After(agora):
		return naJanela
	}
	return vencido
}

func resumirLembrete(x api.Lembrete) ResumoDeLembrete {
	r := ResumoDeLembrete{Id: x.Id, Texto: x.Texto, Organizacao: x.Organizacao, Quando: x.Quando.Format(time.RFC3339), Precisao: string(x.Precisao),
		Situacao: situacao(x, time.Now()), Status: string(x.Status)}
	if x.Curto != nil {
		r.Curto = *x.Curto
	}
	if x.Precisao == api.PrecisaoHora {
		r.AvisoMax = x.AvisoMax
	}
	r.Vence = r.Quando
	if x.Fim != nil {
		r.Fim = x.Fim.In(x.Quando.Location()).Format(time.RFC3339)
		r.Vence = r.Fim
	}
	if x.Recorrencia != nil {
		r.Recorrencia, r.Intervalo = string(*x.Recorrencia), *x.Intervalo
	}
	if x.Serie != nil {
		r.Serie = *x.Serie
	}
	if x.Seguinte != nil {
		r.Seguinte = *x.Seguinte
	}
	return r
}

// alertaNoturno: o grau 3 toca alarme com som 5 min antes; entre 23h e 7h (no fuso do lembrete) o
// MCP avisa quem gravou, sem recusar.
func alertaNoturno(x api.Lembrete) string {
	if x.Precisao != api.PrecisaoHora || x.AvisoMax < 3 {
		return ""
	}
	h := x.Quando.Hour()
	if h >= 7 && h < 23 {
		return ""
	}
	return fmt.Sprintf("%s vai tocar alarme com som às %s, de madrugada (entre 23h e 7h). Gravei assim; "+
		"confirme com o usuário ou baixe com aviso_max 2 (sem som)", x.Id, x.Quando.Add(-5*time.Minute).Format("15:04"))
}

func lerHora(campo, valor string) (time.Time, error) {
	t, err := time.Parse(time.RFC3339, valor)
	if err != nil {
		return t, fmt.Errorf("%s: use RFC 3339 com fuso, como 2026-10-21T09:00:00-03:00 (%v)", campo, err)
	}
	return t, nil
}

func (f *Ferramentas) criarLembrete(ctx context.Context, _ *mcp.CallToolRequest, in NovoLembrete) (*mcp.CallToolResult, ResumoDeLembrete, error) {
	quando, err := lerHora("quando", in.Quando)
	if err != nil {
		return nil, ResumoDeLembrete{}, err
	}
	if in.Precisao == "" {
		return nil, ResumoDeLembrete{}, fmt.Errorf("precisao: informe hora, turno, dia, semana, fim_de_semana ou mes, conforme o que o usuário disse")
	}
	precisao := api.PrecisaoLembrete(in.Precisao)
	novo := api.NovoLembrete{
		Texto: in.Texto, Curto: opcional(in.Curto), Quando: quando, Precisao: &precisao, Organizacao: in.Organizacao, Tarefa: opcional(in.Tarefa), Requisito: opcional(in.Requisito),
	}
	if in.AvisoMax != 0 {
		novo.AvisoMax = &in.AvisoMax
	}
	if in.Fim != "" {
		fim, err := lerHora("fim", in.Fim)
		if err != nil {
			return nil, ResumoDeLembrete{}, err
		}
		novo.Fim = &fim
	}
	if in.Recorrencia != "" {
		r := api.RecorrenciaLembrete(in.Recorrencia)
		novo.Recorrencia = &r
	}
	if in.Intervalo > 0 {
		novo.Intervalo = &in.Intervalo
	}
	var x api.Lembrete
	resp, err := f.cliente.CriarLembrete(ctx, novo, f.autorizar)
	if err := decodificar(resp, err, &x); err != nil {
		return nil, ResumoDeLembrete{}, err
	}
	r := resumirLembrete(x)
	r.Alerta = alertaNoturno(x)
	return nil, r, nil
}

func (f *Ferramentas) proximosLembretes(ctx context.Context, _ *mcp.CallToolRequest, in FiltroDeLembretes) (*mcp.CallToolResult, Lembretes, error) {
	horas := in.Horas
	if horas <= 0 {
		horas = 24
	}
	horizonte := horas * 60
	var p api.Pendencias
	resp, err := f.cliente.ListarPendencias(ctx, &api.ListarPendenciasParams{Horizonte: &horizonte})
	if err := decodificar(resp, err, &p); err != nil {
		return nil, Lembretes{}, err
	}
	agora := time.Now()
	ate := agora.Add(time.Duration(horas) * time.Hour)
	out := Lembretes{Agora: agora.Format(time.RFC3339), Ate: ate.Format(time.RFC3339), Lembretes: []ResumoDeLembrete{}}
	vence := map[string]time.Time{}
	for _, x := range p.Lembretes {
		r := resumirLembrete(x)
		v := x.Quando
		if x.Fim != nil {
			v = *x.Fim
		}
		vence[r.Id] = v
		r.VenceNoPeriodo = v.After(agora) && !v.After(ate)
		out.Lembretes = append(out.Lembretes, r)
	}
	// Primeiro os vencidos, depois os que vencem no período (pelo vencimento), depois os que ainda
	// valem além dele (na janela) e os futuros: "o que vence até amanhã" é vencido mais vence_no_periodo,
	// qualquer que seja a precisão, e o lembrete da semana aberta não passa por atrasado.
	grupo := func(r ResumoDeLembrete) int {
		switch {
		case r.Situacao == vencido:
			return 0
		case r.VenceNoPeriodo:
			return 1
		case r.Situacao == naJanela:
			return 2
		}
		return 3
	}
	sort.SliceStable(out.Lembretes, func(i, j int) bool {
		a, b := out.Lembretes[i], out.Lembretes[j]
		if grupo(a) != grupo(b) {
			return grupo(a) < grupo(b)
		}
		if grupo(a) == 1 {
			return vence[a.Id].Before(vence[b.Id])
		}
		return false
	})
	return nil, out, nil
}

func (f *Ferramentas) adiarLembrete(ctx context.Context, _ *mcp.CallToolRequest, in AdiamentoDeLembrete) (*mcp.CallToolResult, ResumoDeLembrete, error) {
	var a api.Adiamento
	if in.Minutos > 0 {
		a.Minutos = &in.Minutos
	}
	if in.Ate != "" {
		ate, err := lerHora("ate", in.Ate)
		if err != nil {
			return nil, ResumoDeLembrete{}, err
		}
		a.Ate = &ate
	}
	if in.Para != "" {
		para := api.AdiamentoPara(in.Para)
		a.Para = &para
	}
	if in.Precisao != "" {
		p := api.PrecisaoLembrete(in.Precisao)
		a.Precisao = &p
	}
	if !in.MesmoNaJanela {
		var atual api.Lembrete
		resp, err := f.cliente.ObterLembrete(ctx, in.Id)
		if err := decodificar(resp, err, &atual); err != nil {
			return nil, ResumoDeLembrete{}, err
		}
		largas := atual.Precisao == api.PrecisaoSemana || atual.Precisao == api.PrecisaoFimDeSemana || atual.Precisao == api.PrecisaoMes
		if largas && situacao(atual, time.Now()) == naJanela {
			return nil, ResumoDeLembrete{}, fmt.Errorf("%s é de %s e ainda vale até %s: não está atrasado; não adiei. "+
				"Só adie com mesmo_na_janela se o usuário pediu este lembrete pelo nome", atual.Id, atual.Precisao, atual.Fim.In(atual.Quando.Location()).Format(time.RFC3339))
		}
	}
	var x api.Lembrete
	resp, err := f.cliente.AdiarLembrete(ctx, in.Id, a, f.autorizar)
	if err := decodificar(resp, err, &x); err != nil {
		return nil, ResumoDeLembrete{}, err
	}
	return nil, resumirLembrete(x), nil
}

func (f *Ferramentas) alterarLembrete(ctx context.Context, _ *mcp.CallToolRequest, in AlteracaoDeLembrete) (*mcp.CallToolResult, ResumoDeLembrete, error) {
	a := api.AlteracaoLembrete{Texto: opcional(in.Texto), Curto: in.Curto, Organizacao: opcional(in.Organizacao), Tarefa: in.Tarefa, Requisito: in.Requisito, Recorrencia: in.Recorrencia}
	if in.Intervalo > 0 {
		a.Intervalo = &in.Intervalo
	}
	if in.Quando != "" {
		quando, err := lerHora("quando", in.Quando)
		if err != nil {
			return nil, ResumoDeLembrete{}, err
		}
		a.Quando = &quando
	}
	if in.Precisao != "" {
		precisao := api.PrecisaoLembrete(in.Precisao)
		a.Precisao = &precisao
	}
	if in.AvisoMax != 0 {
		a.AvisoMax = &in.AvisoMax
	}
	if in.Fim != "" {
		fim, err := lerHora("fim", in.Fim)
		if err != nil {
			return nil, ResumoDeLembrete{}, err
		}
		a.Fim = &fim
	}
	var x api.Lembrete
	resp, err := f.cliente.AlterarLembrete(ctx, in.Id, a, f.autorizar)
	if err := decodificar(resp, err, &x); err != nil {
		return nil, ResumoDeLembrete{}, err
	}
	r := resumirLembrete(x)
	if a.AvisoMax != nil || a.Quando != nil || a.Precisao != nil {
		r.Alerta = alertaNoturno(x)
	}
	return nil, r, nil
}

func (f *Ferramentas) confirmarLembrete(ctx context.Context, _ *mcp.CallToolRequest, in Id) (*mcp.CallToolResult, ResumoDeLembrete, error) {
	var x api.Lembrete
	resp, err := f.cliente.ConfirmarLembrete(ctx, in.Id, f.autorizar)
	if err := decodificar(resp, err, &x); err != nil {
		return nil, ResumoDeLembrete{}, err
	}
	return nil, resumirLembrete(x), nil
}

func (f *Ferramentas) cancelarLembrete(ctx context.Context, _ *mcp.CallToolRequest, in Id) (*mcp.CallToolResult, ResumoDeLembrete, error) {
	var x api.Lembrete
	resp, err := f.cliente.CancelarLembrete(ctx, in.Id, f.autorizar)
	if err := decodificar(resp, err, &x); err != nil {
		return nil, ResumoDeLembrete{}, err
	}
	return nil, resumirLembrete(x), nil
}

type LembretesRecorrentes struct {
	Lembretes []ResumoDeLembrete `json:"lembretes"`
}

func (f *Ferramentas) lembretesRecorrentes(ctx context.Context, _ *mcp.CallToolRequest, _ Vazio) (*mcp.CallToolResult, LembretesRecorrentes, error) {
	sim := true
	var lista []api.Lembrete
	resp, err := f.cliente.ListarLembretes(ctx, &api.ListarLembretesParams{Recorrentes: &sim})
	if err := decodificar(resp, err, &lista); err != nil {
		return nil, LembretesRecorrentes{}, err
	}
	out := LembretesRecorrentes{Lembretes: []ResumoDeLembrete{}}
	for _, x := range lista {
		out.Lembretes = append(out.Lembretes, resumirLembrete(x))
	}
	return nil, out, nil
}

func (f *Ferramentas) aguardarResposta(ctx context.Context, _ *mcp.CallToolRequest, in Espera) (*mcp.CallToolResult, api.Sessao, error) {
	id, err := f.sessaoAberta()
	if err != nil {
		return nil, api.Sessao{}, err
	}
	var out api.Sessao
	resp, err := f.cliente.AguardarResposta(ctx, id, api.Espera{Mensagem: in.Mensagem}, f.autorizar)
	return nil, out, decodificar(resp, err, &out)
}

func (f *Ferramentas) retomarTrabalho(ctx context.Context, _ *mcp.CallToolRequest, _ Vazio) (*mcp.CallToolResult, api.Sessao, error) {
	id, err := f.sessaoAberta()
	if err != nil {
		return nil, api.Sessao{}, err
	}
	var out api.Sessao
	resp, err := f.cliente.RetomarSessao(ctx, id, f.autorizar)
	return nil, out, decodificar(resp, err, &out)
}

type PanoramaDaVoz struct {
	Sessoes []api.PanoramaDeVoz `json:"sessoes"`
}

type SituacaoDaVoz struct {
	Sessao          string `json:"sessao" jsonschema:"sessão (S-0001) ou tarefa com sessão ativa (T-0001)"`
	EsperarSegundos int    `json:"esperar_segundos,omitempty" jsonschema:"até 20: com o agente trabalhando, espera ele responder algo novo ou parar"`
}

type MensagemDeVoz struct {
	Sessao string `json:"sessao" jsonschema:"sessão (S-0001) ou tarefa com sessão ativa (T-0001)"`
	Texto  string `json:"texto" jsonschema:"o que o usuário pediu, como ele disse"`
}

type MensagemASessao struct {
	Sessao string `json:"sessao" jsonschema:"sessão de destino (S-0001) ou tarefa com sessão ativa (T-0001); para responder, a sessão que mandou a mensagem"`
	Texto  string `json:"texto" jsonschema:"a mensagem, numa linha"`
}

type TeclaDeVoz struct {
	Sessao string `json:"sessao" jsonschema:"sessão (S-0001) ou tarefa com sessão ativa (T-0001)"`
	Tecla  string `json:"tecla" jsonschema:"1, 2, 3, 4, Enter ou Escape"`
}

func (f *Ferramentas) vozPanorama(ctx context.Context, _ *mcp.CallToolRequest, _ Vazio) (*mcp.CallToolResult, PanoramaDaVoz, error) {
	out := PanoramaDaVoz{Sessoes: []api.PanoramaDeVoz{}}
	resp, err := f.cliente.PanoramaDaVoz(ctx, f.autorizar)
	return nil, out, decodificar(resp, err, &out.Sessoes)
}

func (f *Ferramentas) vozSituacao(ctx context.Context, _ *mcp.CallToolRequest, in SituacaoDaVoz) (*mcp.CallToolResult, api.Voz, error) {
	var out api.Voz
	params := &api.ObterVozParams{Esperar: &in.EsperarSegundos}
	if f.ouvir {
		params.Ouvir = &f.ouvir
	}
	resp, err := f.cliente.ObterVoz(ctx, in.Sessao, params, f.autorizar)
	return nil, out, decodificar(resp, err, &out)
}

func (f *Ferramentas) vozEnviar(ctx context.Context, _ *mcp.CallToolRequest, in MensagemDeVoz) (*mcp.CallToolResult, api.PedidoDeVoz, error) {
	var out api.PedidoDeVoz
	resp, err := f.cliente.EnviarVoz(ctx, in.Sessao, api.MensagemDeVoz{Texto: in.Texto}, f.autorizar)
	return nil, out, decodificar(resp, err, &out)
}

func (f *Ferramentas) enviarASessao(ctx context.Context, _ *mcp.CallToolRequest, in MensagemASessao) (*mcp.CallToolResult, api.MensagemEntreSessoes, error) {
	var out api.MensagemEntreSessoes
	if _, err := f.sessaoAberta(); err != nil {
		return nil, out, err
	}
	resp, err := f.cliente.EnviarASessao(ctx, in.Sessao, api.MensagemDeVoz{Texto: in.Texto}, f.autorizar)
	return nil, out, decodificar(resp, err, &out)
}

func (f *Ferramentas) vozTecla(ctx context.Context, _ *mcp.CallToolRequest, in TeclaDeVoz) (*mcp.CallToolResult, api.Voz, error) {
	var out api.Voz
	resp, err := f.cliente.TeclarVoz(ctx, in.Sessao, api.TeclaDeVoz{Tecla: api.TeclaDeVozTecla(in.Tecla)}, f.autorizar)
	return nil, out, decodificar(resp, err, &out)
}
