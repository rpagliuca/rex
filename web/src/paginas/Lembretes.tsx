import { Fragment, type ReactNode, useEffect, useState } from "react"
import { Link, useParams } from "react-router-dom"
import { Calendar1, CalendarDays, CalendarRange, ChevronDown, Clock3, type LucideIcon, Repeat, SunMedium } from "lucide-react"

import {
  type AlteracaoLembrete,
  type Lembrete,
  type PrecisaoLembrete,
  useAdiarLembrete,
  useAlterarLembrete,
  useCancelarLembrete,
  useConfirmarLembrete,
  useCriarLembrete,
  useLembretes,
  useOrganizacoes,
} from "@/api/cliente"
import { Estado } from "@/componentes/Estado"
import { Secao } from "@/componentes/Secao"
import { SessaoDoLembrete } from "@/componentes/SessaoDoLembrete"
import { useOrganizacaoAtual } from "@/hooks/useOrganizacaoAtual"
import { Button } from "@/components/ui/button"
import { Checkbox } from "@/components/ui/checkbox"
import { Input } from "@/components/ui/input"
import { Label } from "@/components/ui/label"
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select"
import { diasVencido, type Horizonte, horizonteDe, horizontesDaMatriz, type Linha, linhasDe, semOcorrenciasSeguintes, venceEm } from "@/lib/centralDeLembretes"
import { type Destino, destinos, separar } from "@/lib/novaData"
import { cn } from "@/lib/utils"

const formatoDaHora = new Intl.DateTimeFormat("pt-BR", { weekday: "short", day: "2-digit", month: "2-digit", hour: "2-digit", minute: "2-digit" })
const formatoDoDia = new Intl.DateTimeFormat("pt-BR", { weekday: "short", day: "2-digit", month: "2-digit" })
const formatoDaSemana = new Intl.DateTimeFormat("pt-BR", { day: "2-digit", month: "2-digit" })
const formatoDoMes = new Intl.DateTimeFormat("pt-BR", { month: "long", year: "numeric" })
const formatoDoFim = new Intl.DateTimeFormat("pt-BR", { weekday: "short", day: "2-digit", month: "2-digit", hour: "2-digit" })

type Turno = "manha" | "almoco" | "tarde" | "noite"
const nomesDoTurno: Record<Turno, string> = { manha: "manhã", almoco: "almoço", tarde: "tarde", noite: "noite" }
// Uma hora dentro de cada turno, para o servidor pôr no início dele (os turnos são da instalação;
// antes da manhã conta como manhã, e 23:59 é sempre noite).
const horaDentroDoTurno: Record<Turno, string> = { manha: "00:00", almoco: "12:30", tarde: "15:00", noite: "23:59" }

// O turno de um lembrete pela hora de início (aproximado: os limites exatos são da instalação).
function turnoDe(quando: string): Turno {
  const h = new Date(quando).getHours()
  return h < 12 ? "manha" : h < 13 ? "almoco" : h < 18 ? "tarde" : "noite"
}

// Até quando vale a janela de semana, fim de semana ou mês ("até sex., 13/11, 18h"); o fim é exclusivo,
// então meia-noite vira o dia anterior.
function ate(l: Lembrete): string {
  if (!l.fim) return ""
  const fim = new Date(l.fim)
  if (fim.getHours() === 0 && fim.getMinutes() === 0) return ` · até ${formatoDoDia.format(new Date(fim.getTime() - 1))}`
  return ` · até ${formatoDoFim.format(fim)}h`
}

function descreverQuando(l: Lembrete): string {
  const d = new Date(l.quando)
  if (l.precisao === "mes") return `${formatoDoMes.format(d)}${ate(l)}`
  if (l.precisao === "semana") return `semana de ${formatoDaSemana.format(d)}${ate(l)}`
  if (l.precisao === "fim_de_semana") return `fim de semana de ${formatoDaSemana.format(d)}${ate(l)}`
  if (l.precisao === "dia") return `${formatoDoDia.format(d)} · o dia todo`
  if (l.precisao === "turno") return `${formatoDoDia.format(d)} · ${nomesDoTurno[turnoDe(l.quando)]}`
  return formatoDaHora.format(d)
}

// Grau de aviso do lembrete de hora marcada: até onde o iPhone escala antes da hora.
const nomesDoAviso: Record<number, string> = { 1: "só ilha", 2: "sem som", 3: "com som" }

function CampoDeAviso({ prefixo, aviso, mudar }: { prefixo: string; aviso: number; mudar: (a: number) => void }) {
  return (
    <div className="space-y-1.5">
      <Label htmlFor={`${prefixo}-aviso`}>Aviso</Label>
      <Select value={String(aviso)} onValueChange={(v) => mudar(Number(v))}>
        <SelectTrigger id={`${prefixo}-aviso`} className="w-32">
          <SelectValue />
        </SelectTrigger>
        <SelectContent>
          <SelectItem value="1">Só ilha</SelectItem>
          <SelectItem value="2">Sem som</SelectItem>
          <SelectItem value="3">Com som</SelectItem>
        </SelectContent>
      </Select>
    </div>
  )
}

// Alarme com som entre 23h e 7h: o formulário avisa, sem impedir.
function avisoNoturno(m: Marcacao, aviso: number): string | undefined {
  if (m.precisao !== "hora" || aviso < 3 || !m.local) return undefined
  const h = new Date(m.local).getHours()
  return h >= 23 || h < 7 ? "Com som entre 23h e 7h: o alarme vai tocar de madrugada." : undefined
}

// A recorrência por extenso: "todo mês", "a cada 2 semanas".
function descreverRecorrencia(l: Lembrete): string | undefined {
  if (!l.recorrencia) return undefined
  const n = l.intervalo ?? 1
  const unidade = { diaria: ["todo dia", "dias"], semanal: ["toda semana", "semanas"], mensal: ["todo mês", "meses"], anual: ["todo ano", "anos"] }[l.recorrencia]
  return n === 1 ? unidade[0] : `a cada ${n} ${unidade[1]}`
}

// A organização de cada lembrete vem dos dados; a ordem segue a lista de organizações da instalação.
function ordemDasOrganizacoes(lembretes: Lembrete[], conhecidas: string[]): string[] {
  const presentes = new Set(lembretes.map((l) => l.organizacao))
  return [...conhecidas.filter((o) => presentes.has(o)), ...[...presentes].filter((o) => !conhecidas.includes(o)).sort()]
}

// Ícones do mesmo traço e tamanho: o tipo do prazo lido de relance, sem cor.
const iconeDaPrecisao: Record<PrecisaoLembrete, LucideIcon> = {
  hora: Clock3,
  turno: SunMedium,
  dia: Calendar1,
  semana: CalendarRange,
  fim_de_semana: CalendarRange,
  mes: CalendarDays,
}

const nomeDaPrecisao: Record<PrecisaoLembrete, string> = {
  hora: "hora marcada",
  turno: "turno",
  dia: "dia",
  semana: "semana",
  fim_de_semana: "fim de semana",
  mes: "mês",
}

function Glifo({ icone: Icone }: { icone: LucideIcon }) {
  return <Icone aria-hidden className="inline size-3.5 shrink-0" strokeWidth={1.75} />
}

// Filtro da matriz: uma organização, um horizonte ou os dois (uma célula).
type Filtro = { organizacao?: string; horizonte?: Horizonte }

// O relógio da central anda de minuto em minuto: um lembrete vence sem precisar recarregar.
function useAgora(): Date {
  const [agora, setAgora] = useState(() => new Date())
  useEffect(() => {
    const t = setInterval(() => setAgora(new Date()), 60_000)
    return () => clearInterval(t)
  }, [])
  return agora
}

// Lembretes como central de controle: a matriz prazo × organização diz quanto há e onde, e filtra
// a lista; a lista agrupa por prazo e, dentro dele, por organização, com seleção para agir em lote.
// Quem avisa no celular e na barra são as integrações da instalação.
export function Lembretes() {
  const { id } = useParams()
  const agora = useAgora()
  const pendentes = useLembretes()
  const encerrados = useLembretes(["confirmado", "cancelado"])
  const organizacoes = useOrganizacoes()
  const [filtro, setFiltro] = useState<Filtro>({})
  const [selecionados, setSelecionados] = useState<Set<string>>(new Set())
  const [aberto, setAberto] = useState<string | undefined>(id)
  const [criando, setCriando] = useState(false)

  const lista = semOcorrenciasSeguintes(pendentes.data ?? [], agora)
  const orgs = ordemDasOrganizacoes(lista, (organizacoes.data ?? []).map((o) => o.nome))
  const horizonte = (l: Lembrete) => horizonteDe(l, agora)
  const contar = (org?: string, h?: Horizonte) =>
    linhasDe(lista.filter((l) => (!org || l.organizacao === org) && (!h || horizonte(l) === h)), agora).length
  const visiveis = lista.filter((l) => !filtro.organizacao || l.organizacao === filtro.organizacao)

  const alternarSelecao = (ids: string[], marcar: boolean) =>
    setSelecionados((atual) => {
      const novo = new Set(atual)
      for (const i of ids) {
        if (marcar) novo.add(i)
        else novo.delete(i)
      }
      return novo
    })
  // A seleção só guarda o que ainda está aberto (um lembrete concluído em outro lugar sai dela).
  const abertos = new Set(lista.map((l) => l.id))
  const selecao = [...selecionados].filter((i) => abertos.has(i))

  const secoes: { id: Horizonte; nome: string }[] = [...horizontesDaMatriz, { id: "adiante", nome: "Mais adiante" }]
  return (
    <div className="space-y-6 pb-40">
      <div className="flex items-center justify-between gap-3">
        <h1 className="font-semibold text-xl">Lembretes</h1>
        <Button variant="outline" onClick={() => setCriando((c) => !c)}>
          {criando ? "Fechar" : "+ Novo lembrete"}
        </Button>
      </div>
      {criando && <NovoLembrete />}
      <Estado carregando={pendentes.isLoading} erro={pendentes.error} />
      {orgs.length > 0 && (
        <Matriz organizacoes={orgs} contar={contar} filtro={filtro} mudar={(f) => (setFiltro(f), setAberto(undefined))} />
      )}
      <LegendaDosGlifos />
      {lista.length === 0 && !pendentes.isLoading && <p className="text-muted-foreground text-sm">Nenhum lembrete agendado.</p>}
      {secoes
        .filter((s) => !filtro.horizonte || filtro.horizonte === s.id)
        .map((s) => {
          const doHorizonte = visiveis.filter((l) => horizonte(l) === s.id)
          if (doHorizonte.length === 0 && s.id !== "turno") return null
          const total = linhasDe(doHorizonte, agora).length
          const conteudo =
            doHorizonte.length === 0 ? (
              <p className="rounded-md border px-3 py-3 text-muted-foreground text-sm">Nada neste turno.</p>
            ) : (
              orgs
                .filter((o) => doHorizonte.some((l) => l.organizacao === o))
                .map((o) => (
                  <CartaoDaOrganizacao
                    key={o}
                    organizacao={o}
                    linhas={linhasDe(
                      doHorizonte.filter((l) => l.organizacao === o),
                      agora,
                    )}
                    vencidos={s.id === "vencido"}
                    agora={agora}
                    selecionados={selecionados}
                    alternar={alternarSelecao}
                    aberto={aberto}
                    abrir={(i) => setAberto((a) => (a === i ? undefined : i))}
                  />
                ))
            )
          return (
            <section key={s.id} className="space-y-3">
              <div className="flex items-baseline justify-between">
                <h2 className="font-semibold text-lg">{s.nome}</h2>
                <span className="text-muted-foreground tabular-nums">{total}</span>
              </div>
              {conteudo}
            </section>
          )
        })}
      <Secao titulo="Encerrados" recolhida>
        <ul className="divide-y rounded-md border">
          {[...(encerrados.data ?? [])].reverse().map((l) => (
            <LinhaDoLembrete
              key={l.id}
              linha={{ lembrete: l, ids: [l.id], maisAntigo: venceEm(l) }}
              agora={agora}
              aberto={aberto === l.id}
              abrir={() => setAberto((a) => (a === l.id ? undefined : l.id))}
            />
          ))}
        </ul>
      </Secao>
      <BarraDeLote lembretes={lista.filter((l) => selecao.includes(l.id))} limpar={() => setSelecionados(new Set())} />
    </div>
  )
}

function Matriz({
  organizacoes,
  contar,
  filtro,
  mudar,
}: {
  organizacoes: string[]
  contar: (org?: string, h?: Horizonte) => number
  filtro: Filtro
  mudar: (f: Filtro) => void
}) {
  const igual = (f: Filtro) => filtro.organizacao === f.organizacao && filtro.horizonte === f.horizonte
  const alternar = (f: Filtro) => mudar(igual(f) ? {} : f)
  const descricao = [filtro.organizacao, horizontesDaMatriz.find((h) => h.id === filtro.horizonte)?.nome].filter(Boolean).join(" · ")
  const celula = (org: string | undefined, h: Horizonte) => {
    const n = contar(org, h)
    const f = { organizacao: org, horizonte: h }
    return (
      <button
        key={`${org ?? ""}-${h}`}
        type="button"
        aria-label={`${org ?? "Todas"}, ${horizontesDaMatriz.find((x) => x.id === h)?.nome}: ${n}`}
        aria-pressed={igual(f)}
        onClick={() => alternar(f)}
        className={cn(
          "min-h-12 rounded-lg border bg-card text-lg tabular-nums transition-colors hover:border-foreground/40",
          !org && "bg-muted",
          n === 0 && "text-base text-muted-foreground",
          h === "vencido" && n > 0 && "font-bold",
          igual(f) && "border-foreground bg-foreground text-background hover:border-foreground",
        )}
      >
        {n || "·"}
      </button>
    )
  }
  return (
    <div className="space-y-2">
      <div className="grid grid-cols-[minmax(4rem,auto)_repeat(7,minmax(0,1fr))] gap-1.5">
        <span />
        {horizontesDaMatriz.map((h) => (
          <button
            key={h.id}
            type="button"
            onClick={() => alternar({ horizonte: h.id })}
            className="self-end pb-0.5 text-center text-muted-foreground text-xs hover:text-foreground"
          >
            {h.nome}
          </button>
        ))}
        <span className="self-center px-1 text-muted-foreground text-sm">Todas</span>
        {horizontesDaMatriz.map((h) => celula(undefined, h.id))}
        {organizacoes.map((o) => (
          <Fragment key={o}>
            <button
              type="button"
              aria-pressed={igual({ organizacao: o })}
              onClick={() => alternar({ organizacao: o })}
              className={cn(
                "self-stretch rounded-lg px-1 text-left font-semibold text-sm",
                igual({ organizacao: o }) && "bg-foreground px-2 text-background",
              )}
            >
              {o}
            </button>
            {horizontesDaMatriz.map((h) => celula(o, h.id))}
          </Fragment>
        ))}
      </div>
      <div className="flex min-h-8 items-center justify-between gap-2 text-muted-foreground text-sm">
        {descricao ? (
          <>
            <span>
              Mostrando: <b className="text-foreground">{descricao}</b>
            </span>
            <button type="button" className="underline" onClick={() => mudar({})}>
              mostrar tudo
            </button>
          </>
        ) : (
          <span>Mostrando tudo · {contar()} itens</span>
        )}
      </div>
    </div>
  )
}

function LegendaDosGlifos() {
  return (
    <p className="flex flex-wrap gap-x-4 gap-y-1 text-muted-foreground text-xs">
      {(
        [
          [Clock3, "hora marcada"],
          [SunMedium, "turno"],
          [Calendar1, "dia"],
          [CalendarRange, "semana"],
          [CalendarDays, "mês"],
          [Repeat, "recorrente"],
        ] as const
      ).map(([icone, nome]) => (
        <span key={nome} className="inline-flex items-center gap-1">
          <Glifo icone={icone} /> {nome}
        </span>
      ))}
      <span>×N ocorrências vencidas da série</span>
    </p>
  )
}

// Um cartão por organização dentro de cada prazo; nos vencidos, do mais antigo ao mais recente, em
// faixas de idade. O cabeçalho seleciona o cartão inteiro.
function CartaoDaOrganizacao({
  organizacao,
  linhas,
  vencidos,
  agora,
  selecionados,
  alternar,
  aberto,
  abrir,
}: {
  organizacao: string
  linhas: Linha[]
  vencidos: boolean
  agora: Date
  selecionados: Set<string>
  alternar: (ids: string[], marcar: boolean) => void
  aberto?: string
  abrir: (id: string) => void
}) {
  const ids = linhas.flatMap((l) => l.ids)
  const todos = ids.every((i) => selecionados.has(i))
  const alguns = !todos && ids.some((i) => selecionados.has(i))
  const item = (l: Linha) => (
    <LinhaDoLembrete
      key={l.lembrete.id}
      linha={l}
      agora={agora}
      aberto={aberto === l.lembrete.id}
      abrir={() => abrir(l.lembrete.id)}
      selecionado={l.ids.every((i) => selecionados.has(i))}
      selecionar={(m) => alternar(l.ids, m)}
    />
  )
  let corpo: ReactNode
  if (vencidos) {
    const faixas = (
      [
        ["14 dias ou mais", (d: number) => d >= 14],
        ["7 a 13 dias", (d: number) => d >= 7 && d < 14],
        ["menos de 7 dias", (d: number) => d < 7],
      ] as const
    )
      .map(([nome, cabe]) => [nome, linhas.filter((l) => cabe(diasVencido(l.maisAntigo, agora)))] as const)
      .filter(([, ls]) => ls.length > 0)
    corpo = faixas.map(([nome, ls]) => (
      <Fragment key={nome}>
        {faixas.length > 1 && (
          <li className="px-3 pt-2 pl-12 text-muted-foreground text-xs">
            {nome} · {ls.length}
          </li>
        )}
        {ls.map(item)}
      </Fragment>
    ))
  } else corpo = linhas.map(item)
  return (
    <div className="overflow-hidden rounded-lg border bg-card">
      <div className="flex items-center gap-3 border-b bg-muted px-3 py-2">
        <Checkbox
          aria-label={`Selecionar todos de ${organizacao}`}
          checked={todos ? true : alguns ? "indeterminate" : false}
          onCheckedChange={(c) => alternar(ids, c === true)}
          className="size-5"
        />
        <b>{organizacao}</b>
        <span className="ml-auto text-muted-foreground text-sm tabular-nums">{linhas.length}</span>
      </div>
      <ul className="divide-y">{corpo}</ul>
    </div>
  )
}

// O prazo em poucos caracteres: a idade do vencido ("14 d") ou até quando vale.
function prazoCurto(l: Linha, agora: Date): string {
  if (l.lembrete.status === "confirmado" || l.lembrete.status === "cancelado") return l.lembrete.status
  const vence = venceEm(l.lembrete)
  if (horizonteDe(l.lembrete, agora) === "vencido") return `${diasVencido(l.maisAntigo, agora)} d`
  const mesmoDia = vence.toDateString() === agora.toDateString()
  if (l.lembrete.precisao === "hora") return mesmoDia ? formatoCurtoDaHora.format(vence) : formatoDaHora.format(vence)
  if (mesmoDia || (vence.getHours() === 0 && vence.getTime() - agora.getTime() < 864e5)) return vence.getHours() ? `até ${vence.getHours()}h` : "hoje"
  return `até ${formatoDoDia.format(vence.getHours() === 0 ? new Date(vence.getTime() - 1) : vence)}`
}
const formatoCurtoDaHora = new Intl.DateTimeFormat("pt-BR", { hour: "2-digit", minute: "2-digit" })

// O id da tarefa já aparece no detalhe: no texto ele só repete.
const semIdDaTarefa = (l: Lembrete) => (l.tarefa ? l.texto.split(` (${l.tarefa})`).join("") : l.texto)

function LinhaDoLembrete({
  linha,
  agora,
  aberto,
  abrir,
  selecionado,
  selecionar,
}: {
  linha: Linha
  agora: Date
  aberto: boolean
  abrir: () => void
  selecionado?: boolean
  selecionar?: (marcar: boolean) => void
}) {
  const l = linha.lembrete
  const n = linha.ids.length
  const texto = semIdDaTarefa(l)
  const vencidoHaMuito = venceEm(l) <= agora && diasVencido(linha.maisAntigo, agora) >= 7
  // Em curso (a janela já começou e ainda vale), o prazo sozinho não diz se é coisa do turno ou do
  // mês: o badge diz a precisão.
  const emCurso = horizonteDe(l, agora) === "curso"
  return (
    <li className={cn("grid grid-cols-[1.25rem_1rem_minmax(0,1fr)_auto] items-start gap-x-2.5 px-3 py-2.5", aberto && "bg-muted/50")}>
      {selecionar ? (
        <Checkbox
          aria-label={`Selecionar ${l.curto ?? l.texto}`}
          checked={selecionado}
          onCheckedChange={(c) => selecionar(c === true)}
          className="mt-0.5 size-5"
        />
      ) : (
        <span />
      )}
      <span className="flex h-6 items-center justify-center text-muted-foreground" title={l.recorrencia ? descreverRecorrencia(l) : l.precisao}>
        <Glifo icone={l.serie ? Repeat : iconeDaPrecisao[l.precisao]} />
      </span>
      {/* Não é <button>: texto dentro de botão não se seleciona para copiar. Arrastar para selecionar
          não abre nem fecha a linha. */}
      <div
        role="button"
        tabIndex={0}
        aria-expanded={aberto}
        onClick={() => {
          if (!window.getSelection()?.toString()) abrir()
        }}
        onKeyDown={(e) => {
          if (e.target === e.currentTarget && (e.key === "Enter" || e.key === " ")) {
            e.preventDefault()
            abrir()
          }
        }}
        className="min-w-0 cursor-pointer select-text text-left outline-none focus-visible:ring-2 focus-visible:ring-ring/50"
      >
        <span className="block font-medium">
          {l.curto || texto}
          {n > 1 && <span className="ml-1.5 rounded border px-1 font-normal text-muted-foreground text-xs">×{n}</span>}
          {emCurso && <span className="ml-1.5 rounded border px-1 font-normal text-muted-foreground text-xs">{nomeDaPrecisao[l.precisao]}</span>}
        </span>
        {l.curto && <span className={cn("block text-muted-foreground text-sm", !aberto && "truncate")}>{texto}</span>}
      </div>
      <span className={cn("text-muted-foreground text-sm tabular-nums leading-6 whitespace-nowrap", vencidoHaMuito && "font-semibold text-foreground")}>
        {prazoCurto(linha, agora)}
      </span>
      {aberto && <DetalheDoLembrete linha={linha} />}
    </li>
  )
}

function DetalheDoLembrete({ linha }: { linha: Linha }) {
  const l = linha.lembrete
  const n = linha.ids.length
  const confirmar = useConfirmarLembrete()
  const cancelar = useCancelarLembrete()
  const [editando, setEditando] = useState(false)
  const [mudandoData, setMudandoData] = useState(false)
  const ativo = l.status !== "confirmado" && l.status !== "cancelado"
  const erro = confirmar.error ?? cancelar.error
  const ocupado = confirmar.isPending || cancelar.isPending
  // Várias ocorrências vencidas da série: a próxima já está na coluna dela, então aqui só se
  // dispensam (uma vencida só segue com as ações normais: pode ser um boleto ainda a pagar).
  const perdida = n > 1 && !!l.serie && venceEm(l) <= new Date()
  return (
    <div className="col-start-3 col-end-5 space-y-2 pt-1 text-sm">
      <div className="flex flex-wrap gap-x-3 gap-y-1 text-muted-foreground text-xs">
        <span className="font-mono">{l.id}</span>
        <span>{descreverQuando(l)}</span>
        {l.precisao === "hora" && <span>{nomesDoAviso[l.aviso_max]}</span>}
        {l.recorrencia && <span className="inline-flex items-center gap-1" title={l.serie ? `série de ${l.serie}` : undefined}>
            <Glifo icone={Repeat} /> {descreverRecorrencia(l)}
          </span>}
        {l.atrasado && l.status === "disparado" && <span>tocou atrasado</span>}
        {l.adiamentos > 0 && <span>adiado {l.adiamentos}×</span>}
        {l.tarefa && (
          <Link to={`/tarefas/${l.tarefa}`} className="hover:underline">
            {l.tarefa}
          </Link>
        )}
        {l.requisito && (
          <Link to={`/requisitos/${l.requisito}`} className="hover:underline">
            {l.requisito}
          </Link>
        )}
        <span>por {l.autor}</span>
      </div>
      {ativo && editando && <EditarLembrete lembrete={l} aoTerminar={() => setEditando(false)} />}
      {ativo && perdida && (
        <div className="space-y-1.5">
          <div className="grid grid-cols-[repeat(auto-fit,minmax(7.5rem,1fr))] gap-1.5">
            <Button size="sm" disabled={ocupado} onClick={() => linha.ids.forEach((i) => confirmar.mutate(i))}>
              Dispensar as {n}
            </Button>
          </div>
          <p className="text-muted-foreground text-xs">
            {n} ocorrências perdidas da série; a próxima segue na coluna do prazo dela.
          </p>
        </div>
      )}
      {ativo && !perdida && !editando && (
        <div className="grid grid-cols-[repeat(auto-fit,minmax(7.5rem,1fr))] gap-1.5">
          <Button size="sm" disabled={ocupado} onClick={() => linha.ids.forEach((i) => confirmar.mutate(i))}>
            {n > 1 ? `Concluir os ${n}` : "Concluir"}
          </Button>
          <Button size="sm" variant="outline" aria-expanded={mudandoData} onClick={() => setMudandoData((m) => !m)}>
            Alterar data <ChevronDown className={cn("size-3.5 transition-transform", mudandoData && "rotate-180")} />
          </Button>
          <Button size="sm" variant="outline" onClick={() => setEditando(true)}>
            Editar
          </Button>
          <SessaoDoLembrete lembrete={l} desligado={ocupado} />
          <Button size="sm" variant="ghost" disabled={ocupado} onClick={() => cancelar.mutate(l.id)}>
            Cancelar
          </Button>
        </div>
      )}
      {ativo && !perdida && !editando && mudandoData && (
        <AlterarData lembrete={l} ocupado={ocupado} outra={() => (setMudandoData(false), setEditando(true))} />
      )}
      {n > 1 && ativo && !perdida && !editando && (
        <p className="text-muted-foreground text-xs">Adiar, editar e cancelar valem para a ocorrência mais recente; as outras {n - 1} seguem vencidas.</p>
      )}
      {erro && <p className="text-destructive">{erro.message}</p>}
    </div>
  )
}

// "Alterar data": os destinos contados do agora, separados em antecipar e adiar pelo prazo atual.
// O lembrete vira da precisão do destino. Fora de série, pela alteração; numa série, pelo adiamento
// com ate e precisao, que vale só para esta ocorrência (a série segue com a precisão e a âncora dela). Na hora marcada, +10 min e +1 h continuam à mão.
function AlterarData({ lembrete: l, ocupado, outra }: { lembrete: Lembrete; ocupado: boolean; outra: () => void }) {
  const alterar = useAlterarLembrete()
  const adiar = useAdiarLembrete()
  const agora = new Date()
  const { antecipar, adiar: depois } = separar(l, agora)
  const minutos = l.precisao === "hora" ? [10, 60] : []
  const ocupadoAqui = ocupado || alterar.isPending || adiar.isPending
  const erro = alterar.error ?? adiar.error
  const mover = (d: Destino) => moverPara(l, d, agora, alterar, adiar).catch(() => {})
  const grupo = (titulo: string, itens: ReactNode) => (
    <div className="grid grid-cols-[5.5rem_1fr] items-start gap-2">
      <span className="pt-1.5 font-medium text-muted-foreground text-xs uppercase tracking-wide">{titulo}</span>
      <div className="grid grid-cols-[repeat(auto-fill,minmax(7.5rem,1fr))] gap-1.5">{itens}</div>
    </div>
  )
  const botao = (d: Destino) => (
    <Button key={d.id} size="sm" variant="outline" disabled={ocupadoAqui} onClick={() => mover(d)}>
      {d.nome}
    </Button>
  )
  return (
    <div className="space-y-2 rounded-md border p-2.5">
      {antecipar.length > 0 && grupo("Antecipar", antecipar.map(botao))}
      {minutos.length + depois.length > 0 &&
        grupo(
          "Adiar",
          <>
            {minutos.map((m) => (
              <Button key={m} size="sm" variant="outline" disabled={ocupadoAqui} onClick={() => adiar.mutate({ id: l.id, minutos: m })}>
                {m === 10 ? "+10 min" : "+1 h"}
              </Button>
            ))}
            {depois.map(botao)}
          </>,
        )}
      <div className="grid grid-cols-[5.5rem_1fr] gap-2">
        <span />
        <div>
          <Button size="sm" variant="ghost" disabled={ocupadoAqui} onClick={outra}>
            Outra data…
          </Button>
          {l.recorrencia && <span className="ml-2 text-muted-foreground text-xs">Na série, só esta ocorrência muda; outra data reancora a série.</span>}
        </div>
      </div>
      {erro && <p className="text-destructive text-sm">{erro.message}</p>}
    </div>
  )
}

// Leva o lembrete para a janela do destino: um instante no meio dela, e o servidor o põe no início.
// Avulso, altera a data e a precisão; na série, adia só esta ocorrência (com a precisão nova).
function moverPara(
  l: Lembrete,
  d: Destino,
  agora: Date,
  alterar: ReturnType<typeof useAlterarLembrete>,
  adiar: ReturnType<typeof useAdiarLembrete>,
) {
  const meio = new Date((d.quando.getTime() + d.fim.getTime()) / 2)
  if (l.recorrencia) {
    const ate = new Date(Math.max(meio.getTime(), agora.getTime() + 60_000))
    return adiar.mutateAsync({ id: l.id, ate: noFuso(ate), precisao: d.precisao })
  }
  return alterar.mutateAsync({ id: l.id, precisao: d.precisao, quando: noFuso(meio) })
}

// Com algo selecionado, sobe a barra de lote: confirmar ou adiar todos de uma vez.
function BarraDeLote({ lembretes, limpar }: { lembretes: Lembrete[]; limpar: () => void }) {
  const confirmar = useConfirmarLembrete()
  const alterar = useAlterarLembrete()
  const adiar = useAdiarLembrete()
  const [erro, setErro] = useState<string>()
  const [ocupado, setOcupado] = useState(false)
  const [mudandoData, setMudandoData] = useState(false)
  const ids = lembretes.map((l) => l.id)
  if (ids.length === 0) return null
  const agora = new Date()
  const aplicar = async (acao: (l: Lembrete) => Promise<unknown>) => {
    setOcupado(true)
    setErro(undefined)
    const resultados = await Promise.allSettled(lembretes.map(acao))
    setOcupado(false)
    const falhas = resultados.filter((r) => r.status === "rejected")
    if (falhas.length) setErro(`${falhas.length} de ${ids.length} não foram: ${(falhas[0] as PromiseRejectedResult).reason?.message ?? ""}`)
    else {
      setMudandoData(false)
      limpar()
    }
  }
  return (
    <div className="fixed inset-x-0 bottom-0 z-20 border-t bg-card px-4 pt-3 pb-[calc(0.75rem+env(safe-area-inset-bottom))] shadow-lg">
      <div className="mx-auto max-w-3xl space-y-2">
        <div className="flex items-center justify-between">
          <b>{ids.length === 1 ? "1 selecionado" : `${ids.length} selecionados`}</b>
          <button type="button" className="text-muted-foreground text-sm underline" onClick={limpar}>
            limpar
          </button>
        </div>
        {mudandoData && (
          <div className="grid grid-cols-[repeat(auto-fill,minmax(7.5rem,1fr))] gap-1.5">
            {destinos(agora).map((d) => (
              <Button key={d.id} size="sm" variant="outline" disabled={ocupado} onClick={() => aplicar((l) => moverPara(l, d, agora, alterar, adiar))}>
                {d.nome}
              </Button>
            ))}
          </div>
        )}
        <div className="grid grid-cols-2 gap-1.5">
          <Button variant="outline" aria-expanded={mudandoData} disabled={ocupado} onClick={() => setMudandoData((m) => !m)}>
            Alterar data <ChevronDown className={cn("size-3.5 transition-transform", mudandoData && "rotate-180")} />
          </Button>
          <Button variant="outline" className="border-foreground font-semibold" disabled={ocupado} onClick={() => aplicar((l) => confirmar.mutateAsync(l.id))}>
            Concluir {ids.length}
          </Button>
        </div>
        {erro && <p className="text-destructive text-sm">{erro}</p>}
      </div>
    </div>
  )
}

// datetime-local não tem fuso: a hora vale no fuso do navegador e vai com o deslocamento dele.
function comFuso(local: string): string {
  const d = new Date(local)
  const minutos = -d.getTimezoneOffset()
  const sinal = minutos >= 0 ? "+" : "-"
  const dois = (n: number) => String(Math.floor(Math.abs(n))).padStart(2, "0")
  return `${local}:00${sinal}${dois(minutos / 60)}:${dois(minutos % 60)}`
}

// O instante com o deslocamento do navegador: o servidor calcula a janela no fuso do que recebe,
// e em UTC o dia começaria às 5h e acabaria às 21h.
function noFuso(d: Date): string {
  return comFuso(horaLocal(d.toISOString()))
}

// A hora do lembrete no fuso do navegador, no formato do datetime-local.
function horaLocal(quando: string): string {
  const d = new Date(quando)
  const dois = (n: number) => String(n).padStart(2, "0")
  return `${d.getFullYear()}-${dois(d.getMonth() + 1)}-${dois(d.getDate())}T${dois(d.getHours())}:${dois(d.getMinutes())}`
}

// Marcacao é o que o formulário guarda de quando: data e hora (hora marcada) ou só a data (turno e
// dia), e o turno.
type Marcacao = { precisao: PrecisaoLembrete; local: string; turno: Turno }

// O lembrete novo já vem como dia, para hoje: o caso mais comum, e basta escrever o texto.
const marcacaoPadrao = (): Marcacao => ({ precisao: "dia", local: horaLocal(new Date().toISOString()).slice(0, 10), turno: "manha" })

function marcacaoDe(l: Lembrete): Marcacao {
  const local = horaLocal(l.quando)
  return { precisao: l.precisao, local: l.precisao === "hora" ? local : local.slice(0, 10), turno: turnoDe(l.quando) }
}

function quandoDe(m: Marcacao): string {
  if (m.precisao === "hora") return comFuso(m.local)
  return comFuso(`${m.local}T${m.precisao === "turno" ? horaDentroDoTurno[m.turno] : "12:00"}`)
}

// Trocar a precisão mantém a data já escolhida.
function trocarPrecisao(m: Marcacao, precisao: PrecisaoLembrete): Marcacao {
  const data = m.local.slice(0, 10)
  return { ...m, precisao, local: precisao === "hora" ? (data ? `${data}T09:00` : "") : data }
}

// Hora marcada (com alarme) ou um turno, dia, semana, fim de semana ou mês (avisados em lote, sem som).
// Em semana, fim de semana e mês, qualquer dia dentro dela serve: o servidor põe no início e grava o fim.
function CamposDeQuando({ prefixo, marcacao: m, mudar }: { prefixo: string; marcacao: Marcacao; mudar: (m: Marcacao) => void }) {
  return (
    <>
      <div className="space-y-1.5">
        <Label htmlFor={`${prefixo}-precisao`}>Precisão</Label>
        <Select value={m.precisao} onValueChange={(v) => mudar(trocarPrecisao(m, v as PrecisaoLembrete))}>
          <SelectTrigger id={`${prefixo}-precisao`} className="w-40">
            <SelectValue />
          </SelectTrigger>
          <SelectContent>
            <SelectItem value="hora">Hora marcada</SelectItem>
            <SelectItem value="turno">Turno</SelectItem>
            <SelectItem value="dia">Dia</SelectItem>
            <SelectItem value="semana">Semana (até sexta)</SelectItem>
            <SelectItem value="fim_de_semana">Fim de semana</SelectItem>
            <SelectItem value="mes">Mês</SelectItem>
          </SelectContent>
        </Select>
      </div>
      <div className="space-y-1.5">
        <Label htmlFor={`${prefixo}-quando`}>Quando</Label>
        <div className="flex gap-2">
          <Input
            id={`${prefixo}-quando`}
            type={m.precisao === "hora" ? "datetime-local" : "date"}
            value={m.local}
            onChange={(e) => mudar({ ...m, local: e.target.value })}
            required
          />
          {m.precisao === "turno" && (
            <Select value={m.turno} onValueChange={(v) => mudar({ ...m, turno: v as Turno })}>
              <SelectTrigger aria-label="Turno" className="w-28">
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                <SelectItem value="manha">Manhã</SelectItem>
                <SelectItem value="almoco">Almoço</SelectItem>
                <SelectItem value="tarde">Tarde</SelectItem>
                <SelectItem value="noite">Noite</SelectItem>
              </SelectContent>
            </Select>
          )}
        </div>
      </div>
    </>
  )
}

// Corrige o lembrete mantendo o id; vai só o que mudou (a hora, se mantida, não é reenviada: a de um
// lembrete disparado já passou e seria recusada; mudar a precisão reenvia a hora). Tarefa ou requisito vazio remove a ligação.
function EditarLembrete({ lembrete: l, aoTerminar }: { lembrete: Lembrete; aoTerminar: () => void }) {
  const alterar = useAlterarLembrete()
  const organizacoes = useOrganizacoes()
  const original = marcacaoDe(l)
  const [texto, setTexto] = useState(l.texto)
  const [marcacao, setMarcacao] = useState(original)
  const [aviso, setAviso] = useState(l.aviso_max)
  const [organizacao, setOrganizacao] = useState(l.organizacao)
  const [tarefa, setTarefa] = useState(l.tarefa ?? "")
  const [requisito, setRequisito] = useState(l.requisito ?? "")
  const prefixo = `editar-${l.id}`
  return (
    <form
      className="flex flex-wrap items-end gap-3 rounded-md border p-3"
      onSubmit={(e) => {
        e.preventDefault()
        const alteracao: AlteracaoLembrete = {}
        if (texto.trim() !== l.texto) alteracao.texto = texto
        if (marcacao.precisao !== original.precisao) alteracao.precisao = marcacao.precisao
        if (alteracao.precisao || marcacao.local !== original.local || (marcacao.precisao === "turno" && marcacao.turno !== original.turno))
          alteracao.quando = quandoDe(marcacao)
        if (marcacao.precisao === "hora" && aviso !== l.aviso_max) alteracao.aviso_max = aviso
        if (organizacao.trim() !== l.organizacao) alteracao.organizacao = organizacao
        if (tarefa.trim() !== (l.tarefa ?? "")) alteracao.tarefa = tarefa.trim()
        if (requisito.trim() !== (l.requisito ?? "")) alteracao.requisito = requisito.trim()
        if (Object.keys(alteracao).length === 0) {
          aoTerminar()
          return
        }
        alterar.mutate({ id: l.id, ...alteracao }, { onSuccess: aoTerminar })
      }}
    >
      <div className="min-w-48 flex-1 space-y-1.5">
        <Label htmlFor={`${prefixo}-texto`}>Lembrar de</Label>
        <Input id={`${prefixo}-texto`} value={texto} onChange={(e) => setTexto(e.target.value)} required />
      </div>
      <CamposDeQuando prefixo={prefixo} marcacao={marcacao} mudar={setMarcacao} />
      {marcacao.precisao === "hora" && <CampoDeAviso prefixo={prefixo} aviso={aviso} mudar={setAviso} />}
      <div className="w-36 space-y-1.5">
        <Label htmlFor={`${prefixo}-organizacao`}>Organização</Label>
        <Input
          id={`${prefixo}-organizacao`}
          list={`${prefixo}-organizacoes`}
          value={organizacao}
          onChange={(e) => setOrganizacao(e.target.value)}
          required
        />
        <datalist id={`${prefixo}-organizacoes`}>
          {(organizacoes.data ?? []).map((o) => (
            <option key={o.nome} value={o.nome} />
          ))}
        </datalist>
      </div>
      <div className="w-28 space-y-1.5">
        <Label htmlFor={`${prefixo}-tarefa`}>Tarefa</Label>
        <Input id={`${prefixo}-tarefa`} placeholder="T-0001" value={tarefa} onChange={(e) => setTarefa(e.target.value)} />
      </div>
      <div className="w-28 space-y-1.5">
        <Label htmlFor={`${prefixo}-requisito`}>Requisito</Label>
        <Input id={`${prefixo}-requisito`} placeholder="R-0001" value={requisito} onChange={(e) => setRequisito(e.target.value)} />
      </div>
      <div className="flex gap-2">
        <Button type="submit" size="sm" disabled={alterar.isPending}>
          Salvar
        </Button>
        <Button type="button" size="sm" variant="ghost" onClick={aoTerminar}>
          Desistir
        </Button>
      </div>
      {avisoNoturno(marcacao, aviso) && <p className="w-full text-amber-600 text-sm">{avisoNoturno(marcacao, aviso)}</p>}
      {alterar.error && <p className="w-full text-destructive text-sm">{alterar.error.message}</p>}
    </form>
  )
}

function NovoLembrete() {
  const criar = useCriarLembrete()
  const organizacoes = useOrganizacoes()
  const atual = useOrganizacaoAtual().organizacao
  const [texto, setTexto] = useState("")
  const [marcacao, setMarcacao] = useState(marcacaoPadrao)
  const [aviso, setAviso] = useState(2)
  const [organizacao, setOrganizacao] = useState(atual)
  return (
    <form
      className="flex flex-wrap items-end gap-3 rounded-md border p-3"
      onSubmit={(e) => {
        e.preventDefault()
        criar.mutate(
          { texto, quando: quandoDe(marcacao), precisao: marcacao.precisao, organizacao, ...(marcacao.precisao === "hora" ? { aviso_max: aviso } : {}) },
          {
            onSuccess: () => {
              setTexto("")
              setMarcacao(marcacaoPadrao())
            },
          },
        )
      }}
    >
      <div className="min-w-48 flex-1 space-y-1.5">
        <Label htmlFor="texto">Lembrar de</Label>
        <Input id="texto" value={texto} onChange={(e) => setTexto(e.target.value)} required />
      </div>
      <CamposDeQuando prefixo="novo" marcacao={marcacao} mudar={setMarcacao} />
      {marcacao.precisao === "hora" && <CampoDeAviso prefixo="novo" aviso={aviso} mudar={setAviso} />}
      <div className="w-36 space-y-1.5">
        <Label htmlFor="organizacao-lembrete">Organização</Label>
        <Input
          id="organizacao-lembrete"
          list="organizacoes-lembrete"
          value={organizacao}
          onChange={(e) => setOrganizacao(e.target.value)}
          required
        />
        <datalist id="organizacoes-lembrete">
          {(organizacoes.data ?? []).map((o) => (
            <option key={o.nome} value={o.nome} />
          ))}
        </datalist>
      </div>
      <Button type="submit" disabled={criar.isPending}>
        Agendar
      </Button>
      {avisoNoturno(marcacao, aviso) && <p className="w-full text-amber-600 text-sm">{avisoNoturno(marcacao, aviso)}</p>}
      {criar.error && <p className="w-full text-destructive text-sm">{criar.error.message}</p>}
    </form>
  )
}
