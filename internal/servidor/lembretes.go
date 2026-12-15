package servidor

import (
	"database/sql"
	"errors"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/rpagliuca/rex/api"
)

func idLembrete(n int64) string { return idCom("L", n) }

// toleranciaDeDisparo: um disparo até este tempo depois da hora não conta como atrasado.
const toleranciaDeDisparo = time.Minute

const colunasLembrete = `id, texto, curto, quando, precisao, organizacao, tarefa_id, requisito_id, status, autor, disparado_em, atrasado,
	adiamentos, confirmado_em, criado_em, atualizado_em, recorrencia, intervalo, ocorrencia, serie_id, seguinte_id, fim, aviso_max`

// pendente: os status que ainda pedem atenção.
var statusPendentes = []api.StatusLembrete{api.Agendado, api.Adiado, api.Disparado}

func (s *Servidor) lerLembrete(linha varredor) (api.Lembrete, error) {
	var x api.Lembrete
	var n int64
	var quando, precisao, status, criado, atualizado string
	var tarefa, requisito sql.NullInt64
	var curto, disparado, confirmado, recorrencia, fim sql.NullString
	var serie, seguinte sql.NullInt64
	var intervalo, ocorrencia int
	var atrasado bool
	if err := linha.Scan(&n, &x.Texto, &curto, &quando, &precisao, &x.Organizacao, &tarefa, &requisito, &status, &x.Autor, &disparado,
		&atrasado, &x.Adiamentos, &confirmado, &criado, &atualizado, &recorrencia, &intervalo, &ocorrencia, &serie, &seguinte, &fim, &x.AvisoMax); err != nil {
		return x, err
	}
	x.Id = idLembrete(n)
	if recorrencia.Valid {
		r := api.RecorrenciaLembrete(recorrencia.String)
		x.Recorrencia, x.Intervalo = &r, &intervalo
	}
	if serie.Valid {
		id := idLembrete(serie.Int64)
		x.Serie, x.Ocorrencia = &id, &ocorrencia
	}
	if seguinte.Valid {
		id := idLembrete(seguinte.Int64)
		x.Seguinte = &id
	}
	if curto.Valid {
		x.Curto = &curto.String
	}
	x.Quando, _ = time.Parse(time.RFC3339, quando)
	x.Precisao = api.PrecisaoLembrete(precisao)
	if fim.Valid {
		t, _ := time.Parse(time.RFC3339, fim.String)
		x.Fim = &t
	} else if x.Precisao != api.PrecisaoHora {
		// Ainda sem o fim gravado (antes de PreencherFins): o padrão da precisão.
		_, t := s.turnos().janela(x.Precisao, x.Quando)
		x.Fim = &t
	}
	x.Status = api.StatusLembrete(status)
	x.Atrasado = &atrasado
	x.CriadoEm = lerMomento(criado)
	x.AtualizadoEm = lerMomento(atualizado)
	if tarefa.Valid {
		id := idTarefa(tarefa.Int64)
		x.Tarefa = &id
	}
	if requisito.Valid {
		id := idRequisito(requisito.Int64)
		x.Requisito = &id
	}
	if disparado.Valid {
		t := lerMomento(disparado.String)
		x.DisparadoEm = &t
	}
	if confirmado.Valid {
		t := lerMomento(confirmado.String)
		x.ConfirmadoEm = &t
	}
	if s.integracao.BasePublica != "" {
		link := strings.TrimRight(s.integracao.BasePublica, "/") + "/#/lembretes/" + x.Id
		x.Link = &link
	}
	return x, nil
}

func (s *Servidor) carregarLembrete(c consultor, n int64) (api.Lembrete, error) {
	x, err := s.lerLembrete(c.QueryRow(`SELECT `+colunasLembrete+` FROM lembretes WHERE id = ?`, n))
	if errors.Is(err, sql.ErrNoRows) {
		return x, falha(http.StatusNotFound, "lembrete %s não encontrado", idLembrete(n))
	}
	return x, err
}

// listarLembretes devolve os que casam com o filtro, por hora marcada.
func (s *Servidor) listarLembretes(c consultor, filtro string, args ...any) ([]api.Lembrete, error) {
	linhas, err := c.Query(`SELECT `+colunasLembrete+` FROM lembretes WHERE `+filtro+` ORDER BY quando_utc, id`, args...)
	if err != nil {
		return nil, err
	}
	defer linhas.Close()
	lembretes := []api.Lembrete{}
	for linhas.Next() {
		x, err := s.lerLembrete(linhas)
		if err != nil {
			return nil, err
		}
		lembretes = append(lembretes, x)
	}
	return lembretes, linhas.Err()
}

func emSQL(status []api.StatusLembrete) (string, []any) {
	marcas := make([]string, len(status))
	args := make([]any, len(status))
	for i, st := range status {
		marcas[i], args[i] = "?", string(st)
	}
	return "status IN (" + strings.Join(marcas, ", ") + ")", args
}

func statusDeLembreteValido(st api.StatusLembrete) bool {
	switch st {
	case api.Agendado, api.Disparado, api.Adiado, api.Confirmado, api.Cancelado:
		return true
	}
	return false
}

func utc(t time.Time) string { return t.UTC().Format(time.RFC3339Nano) }

// ligacoesDoLembrete resolve tarefa e requisito opcionais em números (nil quando vazios).
func ligacoesDoLembrete(tx *sql.Tx, tarefa, requisito *string) (any, any, error) {
	var t, r any
	if tarefa != nil && !vazio(*tarefa) {
		n, err := numero(*tarefa, "T")
		if err != nil {
			return nil, nil, err
		}
		if _, err := carregarTarefa(tx, n); err != nil {
			return nil, nil, err
		}
		t = n
	}
	if requisito != nil && !vazio(*requisito) {
		n, err := numero(*requisito, "R")
		if err != nil {
			return nil, nil, err
		}
		if err := existeRequisito(tx, n); err != nil {
			return nil, nil, err
		}
		r = n
	}
	return t, r, nil
}

func (s *Servidor) ListarLembretes(w http.ResponseWriter, r *http.Request, params api.ListarLembretesParams) {
	status := statusPendentes
	if params.Status != nil {
		status = nil
		for _, st := range strings.Split(*params.Status, ",") {
			st := api.StatusLembrete(strings.TrimSpace(st))
			if !statusDeLembreteValido(st) {
				responderErro(w, falha(http.StatusBadRequest, "status de lembrete inválido: %q", st))
				return
			}
			status = append(status, st)
		}
	}
	filtro, args := emSQL(status)
	if params.Recorrentes != nil && *params.Recorrentes {
		// A ponta de cada série em andamento: recorrente, sem seguinte e não cancelada.
		filtro, args = `recorrencia IS NOT NULL AND seguinte_id IS NULL AND status != ?`, []any{string(api.Cancelado)}
	}
	if params.Ate != nil {
		filtro += ` AND quando_utc <= ?`
		args = append(args, utc(*params.Ate))
	}
	if params.Organizacao != nil {
		filtro += ` AND organizacao = ?`
		args = append(args, *params.Organizacao)
	}
	if params.Tarefa != nil {
		n, err := numero(*params.Tarefa, "T")
		if err != nil {
			responderErro(w, err)
			return
		}
		filtro += ` AND tarefa_id = ?`
		args = append(args, n)
	}
	lembretes, err := s.listarLembretes(s.db, filtro, args...)
	if err != nil {
		responderErro(w, err)
		return
	}
	responder(w, http.StatusOK, lembretes)
}

func (s *Servidor) CriarLembrete(w http.ResponseWriter, r *http.Request) {
	var novo api.NovoLembrete
	if err := ler(r, &novo); err != nil {
		responderErro(w, err)
		return
	}
	var criado api.Lembrete
	err := s.emTransacao(func(tx *sql.Tx) error {
		quem, err := autor(tx, r)
		if err != nil {
			return err
		}
		precisao := api.PrecisaoHora
		if novo.Precisao != nil {
			precisao = *novo.Precisao
		}
		if novo.Quando, err = s.marcar(precisao, novo.Quando); err != nil {
			return err
		}
		novo.Precisao = &precisao
		criado, err = s.inserirLembrete(tx, quem, novo)
		return err
	})
	if err != nil {
		responderErro(w, err)
		return
	}
	responder(w, http.StatusCreated, criado)
}

// maxCurto: o resumo da ilha do iPhone mostra "16:50 " + a palavra-chave num valor de 16 caracteres.
const maxCurto = 10

// curtoDoLembrete: a palavra-chave aparada; vazia (ou ausente) vira NULL.
func curtoDoLembrete(c *string) (any, error) {
	if c == nil || vazio(*c) {
		return nil, nil
	}
	v := strings.TrimSpace(*c)
	if n := utf8.RuneCountInString(v); n > maxCurto {
		return nil, falha(http.StatusBadRequest, "curto tem no máximo %d caracteres (%q tem %d)", maxCurto, v, n)
	}
	return v, nil
}

// avisoPadrao: sem grau informado, o lembrete de hora marcada avisa sem som (ilha, notificação
// silenciosa e lâmpada), nunca com alarme.
const avisoPadrao = 2

// avisoDoLembrete confere o grau de aviso: 1 (só a ilha), 2 (sem som) ou 3 (com som).
func avisoDoLembrete(a *int) (int, error) {
	if a == nil {
		return avisoPadrao, nil
	}
	if *a < 1 || *a > 3 {
		return 0, falha(http.StatusBadRequest, "aviso_max é 1 (só a ilha), 2 (sem som) ou 3 (com som), não %d", *a)
	}
	return *a, nil
}

// inserirLembrete grava um lembrete agendado e o evento; não confere se a hora já passou (o
// agendador o dispara como atrasado).
func (s *Servidor) inserirLembrete(tx *sql.Tx, quem string, novo api.NovoLembrete) (api.Lembrete, error) {
	if vazio(novo.Texto) {
		return api.Lembrete{}, falha(http.StatusBadRequest, "o texto é obrigatório")
	}
	if vazio(novo.Organizacao) {
		return api.Lembrete{}, falha(http.StatusBadRequest, "a organização é obrigatória")
	}
	if novo.Quando.IsZero() {
		return api.Lembrete{}, falha(http.StatusBadRequest, "a hora marcada é obrigatória")
	}
	precisao := api.PrecisaoHora
	if novo.Precisao != nil {
		precisao = *novo.Precisao
	}
	curto, err := curtoDoLembrete(novo.Curto)
	if err != nil {
		return api.Lembrete{}, err
	}
	aviso, err := avisoDoLembrete(novo.AvisoMax)
	if err != nil {
		return api.Lembrete{}, err
	}
	tarefa, requisito, err := ligacoesDoLembrete(tx, novo.Tarefa, novo.Requisito)
	if err != nil {
		return api.Lembrete{}, err
	}
	intervalo := 1
	if novo.Intervalo != nil {
		intervalo = *novo.Intervalo
	}
	var recorrencia, serieInicio any
	if novo.Recorrencia != nil {
		if err := validarRecorrencia(*novo.Recorrencia, intervalo, precisao); err != nil {
			return api.Lembrete{}, err
		}
		recorrencia, serieInicio = string(*novo.Recorrencia), novo.Quando.Format(time.RFC3339)
	} else if novo.Intervalo != nil {
		return api.Lembrete{}, falha(http.StatusBadRequest, "intervalo só com recorrência")
	}
	fim, fimUTC, err := s.fimDoLembrete(precisao, novo.Quando, novo.Fim)
	if err != nil {
		return api.Lembrete{}, err
	}
	agora := s.momento()
	res, err := tx.Exec(`INSERT INTO lembretes (texto, curto, quando, quando_utc, precisao, organizacao, tarefa_id, requisito_id, autor, criado_em, atualizado_em,
		recorrencia, intervalo, serie_inicio, fim, fim_utc, aviso_max)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, strings.TrimSpace(novo.Texto), curto, novo.Quando.Format(time.RFC3339), utc(novo.Quando),
		string(precisao), strings.TrimSpace(novo.Organizacao), tarefa, requisito, quem, agora, agora, recorrencia, intervalo, serieInicio, fim, fimUTC, aviso)
	if err != nil {
		return api.Lembrete{}, err
	}
	n, err := res.LastInsertId()
	if err != nil {
		return api.Lembrete{}, err
	}
	if recorrencia != nil {
		if _, err := tx.Exec(`UPDATE lembretes SET serie_id = id WHERE id = ?`, n); err != nil {
			return api.Lembrete{}, err
		}
	}
	criado, err := s.carregarLembrete(tx, n)
	if err != nil {
		return criado, err
	}
	dados := map[string]any{"quando": criado.Quando, "precisao": criado.Precisao, "aviso_max": criado.AvisoMax}
	if criado.Fim != nil {
		dados["fim"] = criado.Fim.Format(time.RFC3339)
	}
	if criado.Recorrencia != nil {
		dados["recorrencia"], dados["intervalo"] = *criado.Recorrencia, *criado.Intervalo
	}
	return criado, s.registrarEvento(tx, quem, criado.Id, "lembrete_criado", dados)
}

func (s *Servidor) ObterLembrete(w http.ResponseWriter, r *http.Request, id api.Id) {
	n, err := numero(id, "L")
	if err != nil {
		responderErro(w, err)
		return
	}
	x, err := s.carregarLembrete(s.db, n)
	if err != nil {
		responderErro(w, err)
		return
	}
	responder(w, http.StatusOK, x)
}

// operarLembrete carrega o lembrete numa transação, recusa os finais e aplica f.
func (s *Servidor) operarLembrete(w http.ResponseWriter, r *http.Request, id api.Id, corpo any,
	f func(tx *sql.Tx, quem string, n int64, atual api.Lembrete) error) {
	n, err := numero(id, "L")
	if err != nil {
		responderErro(w, err)
		return
	}
	if corpo != nil {
		if err := ler(r, corpo); err != nil {
			responderErro(w, err)
			return
		}
	}
	var x api.Lembrete
	err = s.emTransacao(func(tx *sql.Tx) error {
		quem, err := autor(tx, r)
		if err != nil {
			return err
		}
		atual, err := s.carregarLembrete(tx, n)
		if err != nil {
			return err
		}
		if err := f(tx, quem, n, atual); err != nil {
			return err
		}
		x, err = s.carregarLembrete(tx, n)
		return err
	})
	if err != nil {
		responderErro(w, err)
		return
	}
	responder(w, http.StatusOK, x)
}

func final(x api.Lembrete) error {
	if x.Status == api.Confirmado || x.Status == api.Cancelado {
		return falha(http.StatusConflict, "o lembrete %s já está %s", x.Id, x.Status)
	}
	return nil
}

func (s *Servidor) AlterarLembrete(w http.ResponseWriter, r *http.Request, id api.Id) {
	var alteracao api.AlteracaoLembrete
	s.operarLembrete(w, r, id, &alteracao, func(tx *sql.Tx, quem string, n int64, atual api.Lembrete) error {
		if err := final(atual); err != nil {
			return err
		}
		campos := map[string]any{}
		var sets []string
		var args []any
		definir := func(coluna string, valor any) {
			sets = append(sets, coluna+" = ?")
			args = append(args, valor)
			campos[coluna] = valor
		}
		if alteracao.Texto != nil {
			if vazio(*alteracao.Texto) {
				return falha(http.StatusBadRequest, "o texto não pode ficar vazio")
			}
			definir("texto", strings.TrimSpace(*alteracao.Texto))
		}
		if alteracao.Curto != nil {
			curto, err := curtoDoLembrete(alteracao.Curto)
			if err != nil {
				return err
			}
			definir("curto", curto)
		}
		if alteracao.AvisoMax != nil {
			aviso, err := avisoDoLembrete(alteracao.AvisoMax)
			if err != nil {
				return err
			}
			definir("aviso_max", aviso)
		}
		if alteracao.Organizacao != nil {
			if vazio(*alteracao.Organizacao) {
				return falha(http.StatusBadRequest, "a organização não pode ficar vazia")
			}
			definir("organizacao", strings.TrimSpace(*alteracao.Organizacao))
		}
		precisao, quando := atual.Precisao, atual.Quando
		if alteracao.Quando != nil || alteracao.Precisao != nil {
			if alteracao.Precisao != nil {
				precisao = *alteracao.Precisao
				definir("precisao", string(precisao))
			}
			if alteracao.Quando != nil {
				quando = *alteracao.Quando
			}
			var err error
			quando, err = s.marcar(precisao, quando)
			if err != nil {
				return err
			}
			if alteracao.Quando != nil || !quando.Equal(atual.Quando) {
				definir("quando", quando.Format(time.RFC3339))
				sets, args = append(sets, "quando_utc = ?"), append(args, utc(quando))
				if atual.Status == api.Disparado {
					definir("status", string(api.Agendado))
				}
			}
		}
		// O fim acompanha a janela: informado, vale o informado; mudar quando ou precisão sem ele
		// volta ao padrão da precisão.
		if alteracao.Quando != nil || alteracao.Precisao != nil || alteracao.Fim != nil {
			fim, fimUTC, err := s.fimDoLembrete(precisao, quando, alteracao.Fim)
			if err != nil {
				return err
			}
			definir("fim", fim)
			sets, args = append(sets, "fim_utc = ?"), append(args, fimUTC)
		}
		if alteracao.Tarefa != nil || alteracao.Requisito != nil {
			tarefa, requisito, err := ligacoesDoLembrete(tx, alteracao.Tarefa, alteracao.Requisito)
			if err != nil {
				return err
			}
			if alteracao.Tarefa != nil {
				definir("tarefa_id", tarefa)
			}
			if alteracao.Requisito != nil {
				definir("requisito_id", requisito)
			}
		}
		// Recorrência: a que fica depois da alteração, validada contra a precisão final; mudar a
		// recorrência, o intervalo, a hora ou a precisão de um recorrente reancora a série aqui.
		var recorrencia *api.RecorrenciaLembrete
		intervalo := 1
		if atual.Recorrencia != nil {
			recorrencia, intervalo = atual.Recorrencia, *atual.Intervalo
		}
		if alteracao.Recorrencia != nil {
			recorrencia = nil
			if !vazio(*alteracao.Recorrencia) {
				r := api.RecorrenciaLembrete(strings.TrimSpace(*alteracao.Recorrencia))
				recorrencia = &r
			}
		}
		if alteracao.Intervalo != nil {
			if recorrencia == nil {
				return falha(http.StatusBadRequest, "intervalo só com recorrência")
			}
			intervalo = *alteracao.Intervalo
		}
		if recorrencia == nil && atual.Recorrencia != nil {
			definir("recorrencia", nil)
			sets = append(sets, "intervalo = 1")
		}
		if recorrencia != nil && (alteracao.Recorrencia != nil || alteracao.Intervalo != nil || alteracao.Quando != nil || alteracao.Precisao != nil) {
			if err := validarRecorrencia(*recorrencia, intervalo, precisao); err != nil {
				return err
			}
			definir("recorrencia", string(*recorrencia))
			definir("intervalo", intervalo)
			definir("serie_inicio", quando.Format(time.RFC3339))
			definir("precisao_da_serie", nil) // a precisão desta ocorrência passa a ser a da série
			definir("ocorrencia", 0)
			if atual.Serie == nil {
				definir("serie_id", n)
			}
		}
		if len(sets) == 0 {
			return falha(http.StatusBadRequest, "nenhum campo para alterar")
		}
		sets = append(sets, "atualizado_em = ?")
		args = append(args, s.momento(), n)
		if _, err := tx.Exec(`UPDATE lembretes SET `+strings.Join(sets, ", ")+` WHERE id = ?`, args...); err != nil {
			return err
		}
		if err := s.registrarEvento(tx, quem, atual.Id, "lembrete_alterado", campos); err != nil {
			return err
		}
		// Tornado recorrente depois de disparar: a próxima ocorrência sai já.
		depois, err := s.carregarLembrete(tx, n)
		if err != nil || depois.Status != api.Disparado {
			return err
		}
		return s.gerarSeguinte(tx, quem, depois)
	})
}

func (s *Servidor) ConfirmarLembrete(w http.ResponseWriter, r *http.Request, id api.Id) {
	s.operarLembrete(w, r, id, nil, func(tx *sql.Tx, quem string, n int64, atual api.Lembrete) error {
		if atual.Status == api.Confirmado {
			return nil
		}
		if err := final(atual); err != nil {
			return err
		}
		agora := s.momento()
		if _, err := tx.Exec(`UPDATE lembretes SET status = ?, confirmado_em = ?, atualizado_em = ? WHERE id = ?`,
			string(api.Confirmado), agora, agora, n); err != nil {
			return err
		}
		if err := s.registrarEvento(tx, quem, atual.Id, "lembrete_confirmado", nil); err != nil {
			return err
		}
		// Confirmado antes de disparar, o recorrente ainda não gerou a próxima ocorrência.
		return s.gerarSeguinte(tx, quem, atual)
	})
}

func (s *Servidor) AdiarLembrete(w http.ResponseWriter, r *http.Request, id api.Id) {
	var adiamento api.Adiamento
	s.operarLembrete(w, r, id, &adiamento, func(tx *sql.Tx, quem string, n int64, atual api.Lembrete) error {
		if err := final(atual); err != nil {
			return err
		}
		campos := 0
		for _, presente := range []bool{adiamento.Ate != nil, adiamento.Minutos != nil, adiamento.Para != nil} {
			if presente {
				campos++
			}
		}
		if campos > 1 {
			return falha(http.StatusBadRequest, "informe só um de ate, minutos ou para")
		}
		precisao := atual.Precisao
		var quando time.Time
		switch {
		case adiamento.Ate != nil:
			quando = *adiamento.Ate
		case adiamento.Minutos != nil && *adiamento.Minutos >= 1:
			quando = baseDoAdiamento(atual, s.agora()).Add(time.Duration(*adiamento.Minutos) * time.Minute).Truncate(time.Second)
		case adiamento.Para != nil:
			var err error
			quando, precisao, err = s.adiarPara(atual, *adiamento.Para)
			if err != nil {
				return err
			}
		default:
			return falha(http.StatusBadRequest, "informe ate, minutos (pelo menos 1) ou para")
		}
		// Precisão nova só desta ocorrência: o lembrete vai para o início da janela que contém ate.
		precisaoDaSerie := ""
		if adiamento.Precisao != nil {
			if adiamento.Ate == nil {
				return falha(http.StatusBadRequest, "precisao só vale junto com ate")
			}
			precisao = *adiamento.Precisao
			var err error
			if quando, err = s.marcar(precisao, quando); err != nil {
				return err
			}
			if atual.Recorrencia != nil && *atual.Recorrencia != "" && precisao != atual.Precisao {
				precisaoDaSerie = string(atual.Precisao)
			}
		}
		// A janela vai junto: o fim volta ao padrão da precisão a partir da nova hora.
		fim, fimUTC, err := s.fimDoLembrete(precisao, quando, nil)
		if err != nil {
			return err
		}
		// Na hora marcada, a nova hora precisa estar no futuro; numa janela, basta que ela não tenha
		// acabado (antecipar para hoje põe o lembrete no começo do dia, que pode já ter passado).
		if precisao == api.PrecisaoHora || adiamento.Precisao == nil {
			if !quando.After(s.agora()) {
				return falha(http.StatusBadRequest, "a nova hora precisa estar no futuro: %s", quando.Format(time.RFC3339))
			}
		} else if _, fimDaJanela := s.turnos().janela(precisao, quando); !fimDaJanela.After(s.agora()) {
			return falha(http.StatusBadRequest, "a janela escolhida já acabou: %s", fimDaJanela.Format(time.RFC3339))
		}
		if _, err := tx.Exec(`UPDATE lembretes SET status = ?, quando = ?, quando_utc = ?, precisao = ?, fim = ?, fim_utc = ?, adiamentos = adiamentos + 1, atualizado_em = ?,
			precisao_da_serie = COALESCE(precisao_da_serie, NULLIF(?, '')) WHERE id = ?`,
			string(api.Adiado), quando.Format(time.RFC3339), utc(quando), string(precisao), fim, fimUTC, s.momento(), precisaoDaSerie, n); err != nil {
			return err
		}
		dados := map[string]any{"quando": quando.Format(time.RFC3339)}
		if precisao != atual.Precisao {
			dados["precisao"] = precisao
		}
		if fim != nil {
			dados["fim"] = fim
		}
		return s.registrarEvento(tx, quem, atual.Id, "lembrete_adiado", dados)
	})
}

// baseDoAdiamento: adiar conta da hora marcada enquanto ela não passou (adiar o compromisso, não
// antecipá-lo), e do agora depois que passou. Sempre no fuso em que o lembrete foi pedido.
func baseDoAdiamento(atual api.Lembrete, agora time.Time) time.Time {
	if atual.Quando.After(agora) {
		return atual.Quando
	}
	return agora.In(atual.Quando.Location())
}

// adiarPara calcula a nova hora e a precisão de "próximo turno", "amanhã" e "próxima semana", a partir da mesma base
// do adiamento por minutos. Fora de recorrente, o lembrete vira de turno, dia ou semana (sem alarme); num
// recorrente a precisão fica, porque a próxima ocorrência a copia.
func (s *Servidor) adiarPara(atual api.Lembrete, para api.AdiamentoPara) (time.Time, api.PrecisaoLembrete, error) {
	base := baseDoAdiamento(atual, s.agora())
	recorrente := atual.Recorrencia != nil && *atual.Recorrencia != ""
	t := s.turnos()
	switch para {
	case api.ProximoTurno:
		_, fimDoTurno := t.janela(api.PrecisaoTurno, base)
		inicio, _ := t.janela(api.PrecisaoTurno, fimDoTurno)
		if recorrente {
			return inicio, atual.Precisao, nil
		}
		return inicio, api.PrecisaoTurno, nil
	case api.Amanha:
		if recorrente {
			h := atual.Quando.In(base.Location())
			d := base.AddDate(0, 0, 1)
			return time.Date(d.Year(), d.Month(), d.Day(), h.Hour(), h.Minute(), h.Second(), 0, base.Location()), atual.Precisao, nil
		}
		d := base.AddDate(0, 0, 1)
		inicio, _ := t.janela(api.PrecisaoDia, time.Date(d.Year(), d.Month(), d.Day(), 12, 0, 0, 0, base.Location()))
		return inicio, api.PrecisaoDia, nil
	case api.ProximaSemana:
		if recorrente {
			return atual.Quando.In(base.Location()).AddDate(0, 0, 7), atual.Precisao, nil
		}
		// A janela de semana de um sábado ou domingo já é a que começa na segunda: é ela. Dentro de
		// uma semana (de segunda de manhã a sexta à noite), a seguinte.
		inicio, fim := t.janela(api.PrecisaoSemana, base)
		if !base.Before(inicio) {
			inicio, _ = t.janela(api.PrecisaoSemana, fim)
		}
		return inicio, api.PrecisaoSemana, nil
	}
	return time.Time{}, "", falha(http.StatusBadRequest, "para inválido: %q (proximo_turno, amanha ou proxima_semana)", para)
}

func (s *Servidor) CancelarLembrete(w http.ResponseWriter, r *http.Request, id api.Id) {
	s.operarLembrete(w, r, id, nil, func(tx *sql.Tx, quem string, n int64, atual api.Lembrete) error {
		if err := final(atual); err != nil {
			return err
		}
		if _, err := tx.Exec(`UPDATE lembretes SET status = ?, atualizado_em = ? WHERE id = ?`,
			string(api.Cancelado), s.momento(), n); err != nil {
			return err
		}
		return s.registrarEvento(tx, quem, atual.Id, "lembrete_cancelado", nil)
	})
}

// fimDoLembrete devolve as colunas fim e fim_utc de um lembrete com a janela começando em quando:
// NULL na precisão hora, o fim informado (depois do início) ou, sem ele, o padrão da precisão.
func (s *Servidor) fimDoLembrete(p api.PrecisaoLembrete, quando time.Time, informado *time.Time) (any, any, error) {
	if p == api.PrecisaoHora {
		if informado != nil {
			return nil, nil, falha(http.StatusBadRequest, "a precisão hora não tem fim de janela: vence na própria hora")
		}
		return nil, nil, nil
	}
	_, fim := s.turnos().janela(p, quando)
	if informado != nil {
		if !informado.After(quando) {
			return nil, nil, falha(http.StatusBadRequest, "o fim (%s) precisa ser depois do início da janela (%s)",
				informado.Format(time.RFC3339), quando.Format(time.RFC3339))
		}
		fim = informado.In(quando.Location())
	}
	return fim.Format(time.RFC3339), utc(fim), nil
}

// PreencherFins grava o fim dos lembretes de janela que ainda não o têm (os anteriores à migração
// 0020), pelo padrão da precisão. Roda ao subir o servidor, depois das integrações (que definem os
// turnos); devolve quantos preencheu.
func (s *Servidor) PreencherFins() (int, error) {
	n := 0
	err := s.emTransacao(func(tx *sql.Tx) error {
		lembretes, err := s.listarLembretes(tx, `fim IS NULL AND precisao != ?`, string(api.PrecisaoHora))
		if err != nil {
			return err
		}
		for _, x := range lembretes {
			fim, fimUTC, err := s.fimDoLembrete(x.Precisao, x.Quando, nil)
			if err != nil {
				return err
			}
			if _, err := tx.Exec(`UPDATE lembretes SET fim = ?, fim_utc = ? WHERE id = ?`, fim, fimUTC, mustNumero(x.Id, "L")); err != nil {
				return err
			}
		}
		n = len(lembretes)
		return nil
	})
	return n, err
}

// DispararVencidos marca como disparados os lembretes agendados ou adiados cuja hora chegou, com
// um evento cada; os que venceram há mais que a tolerância (servidor parado) saem como atrasados.
// O agendador chama periodicamente; devolve quantos disparou.
func (s *Servidor) DispararVencidos() (int, error) {
	disparados := 0
	err := s.emTransacao(func(tx *sql.Tx) error {
		agora := s.agora()
		filtro, args := emSQL([]api.StatusLembrete{api.Agendado, api.Adiado})
		vencidos, err := s.listarLembretes(tx, filtro+` AND quando_utc <= ?`, append(args, utc(agora))...)
		if err != nil {
			return err
		}
		for _, x := range vencidos {
			// Turno e dia valem até o fim da janela: disparar depois do início não é atraso.
			atrasado := x.Precisao == api.PrecisaoHora && agora.Sub(x.Quando) > toleranciaDeDisparo
			if _, err := tx.Exec(`UPDATE lembretes SET status = ?, disparado_em = ?, atrasado = ?, atualizado_em = ? WHERE id = ?`,
				string(api.Disparado), s.momento(), atrasado, s.momento(), mustNumero(x.Id, "L")); err != nil {
				return err
			}
			if err := s.registrarEvento(tx, "agendador", x.Id, "lembrete_disparado", map[string]any{
				"quando": x.Quando.Format(time.RFC3339), "atrasado": atrasado,
			}); err != nil {
				return err
			}
			if err := s.gerarSeguinte(tx, "agendador", x); err != nil {
				return err
			}
		}
		disparados = len(vencidos)
		return nil
	})
	return disparados, err
}
