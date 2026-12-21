import { Link, useParams } from "react-router-dom"

import { useSessoesDaTarefa, useTarefa } from "@/api/cliente"
import { AlterarStatus } from "@/componentes/AlterarStatus"
import { CartaoSessao } from "@/componentes/CartaoSessao"
import { ComponentesLigados } from "@/componentes/ComponentesLigados"
import { Estado } from "@/componentes/Estado"
import { ForaDaOrganizacao } from "@/componentes/ForaDaOrganizacao"
import { useOrganizacaoAtual } from "@/hooks/useOrganizacaoAtual"
import { Voltar } from "@/componentes/Voltar"
import { Eventos } from "@/componentes/Eventos"
import { Data } from "@/componentes/rotulos"
import { RequisitosDaTarefa } from "@/componentes/RequisitosDaTarefa"
import { Secao } from "@/componentes/Secao"
import { Texto } from "@/componentes/Texto"

export function Tarefa() {
  const { id = "" } = useParams()
  const tarefa = useTarefa(id)
  const { organizacao } = useOrganizacaoAtual()
  const sessoes = useSessoesDaTarefa(id)
  const t = tarefa.data
  if (!t) return <Estado carregando={tarefa.isLoading} erro={tarefa.error} />
  if (organizacao && t.organizacao !== organizacao) return <ForaDaOrganizacao />

  return (
    <div className="space-y-6">
      <header className="space-y-2">
        <Voltar para="/tarefas" rotulo="Tarefas" />
        <h1 className="font-semibold text-xl">{t.titulo}</h1>
        <AlterarStatus tarefa={t} />
        <div className="flex flex-wrap items-center gap-x-3 gap-y-1 text-muted-foreground text-sm">
          <span className="font-mono">{t.id}</span>
          <span>{t.organizacao}</span>
          <span>
            criada <Data valor={t.criada_em} />
          </span>
          <span>
            atualizada <Data valor={t.atualizada_em} />
          </span>
          {t.template && (
            <Link to={`/templates/${t.template}`} className="hover:underline">
              instância da pré-moldada {t.template}
            </Link>
          )}
          {t.sessao_ativa && (
            <Link to={`/sessoes/${t.sessao_ativa}`} className="text-tom-andamento-fg hover:underline">
              ● sessão ativa {t.sessao_ativa}
            </Link>
          )}
        </div>
      </header>

      {t.requisitos_obsoletos && (
        <div className="space-y-1 rounded-md border border-tom-atencao-borda bg-tom-atencao/50 p-3 text-sm">
          <p className="font-medium">Precisa de decisão</p>
          <p>
            Tenta atender {t.requisitos_obsoletos.length > 1 ? "requisitos obsoletos" : "um requisito obsoleto"} (
            {t.requisitos_obsoletos.map((rid, i) => (
              <span key={rid}>
                {i > 0 && ", "}
                <Link to={`/requisitos/${rid}`} className="font-mono underline">
                  {rid}
                </Link>
              </span>
            ))}
            ): conclua a tarefa, ligue-a a outro requisito ou desvincule-a.
          </p>
        </div>
      )}

      <Secao titulo="Requisitos que ela tenta atender">
        <RequisitosDaTarefa tarefa={t} />
      </Secao>
      <Secao titulo="Componentes">
        <ComponentesLigados alvo="tarefas" id={t.id} ligados={t.componentes ?? []} organizacao={t.organizacao} />
      </Secao>
      {t.regras && (
        <Secao titulo="Regras contínuas">
          <p className="mb-1 text-muted-foreground text-xs">
            O agente da tarefa as recebe a cada mensagem e depois de cada compactação do chat.
          </p>
          <Texto>{t.regras}</Texto>
        </Secao>
      )}
      <Secao titulo="Resumo para retomar">
        <Texto>{t.resumo}</Texto>
      </Secao>
      <Secao titulo="Descrição">
        <Texto>{t.descricao}</Texto>
      </Secao>
      <Secao titulo={`Sessões de trabalho${sessoes.data ? ` (${sessoes.data.length})` : ""}`}>
        <Estado carregando={sessoes.isLoading} erro={sessoes.error} />
        <div className="space-y-2">
          {sessoes.data?.map((s) => <CartaoSessao key={s.id} sessao={s} comTarefa={s.tarefas.length > 1} />)}
        </div>
      </Secao>
      <Secao titulo="Eventos" recolhida>
        <Eventos entidade={t.id} />
      </Secao>
    </div>
  )
}
