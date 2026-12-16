import type { Lembrete } from "@/api/cliente"

// A central de lembretes agrupa pelo prazo (quando o lembrete vence), não pela precisão: o que
// venceu sem confirmação, o que está em curso (vence no fim do período atual, ou a hora marcada já
// chegou e o turno dela ainda não acabou), e, do que ainda não começou, o que vence até o fim do turno atual, até a meia-noite,
// até a meia-noite de amanhã, nos próximos 7 dias e até o fim do mês. O que vence depois fica fora da matriz, em "Mais adiante".
export type Horizonte = "vencido" | "curso" | "turno" | "hoje" | "amanha" | "semana" | "mes" | "adiante"

export const horizontesDaMatriz: { id: Exclude<Horizonte, "adiante">; nome: string }[] = [
  { id: "vencido", nome: "Vencidos" },
  { id: "curso", nome: "Em curso" },
  { id: "turno", nome: "Turno" },
  { id: "hoje", nome: "Hoje" },
  { id: "amanha", nome: "Amanhã" },
  { id: "semana", nome: "7 dias" },
  { id: "mes", nome: "Mês" },
]

// Quando o lembrete vence: o fim da janela, ou a própria hora na precisão hora.
export const venceEm = (l: Lembrete) => new Date(l.fim ?? l.quando)

// Fim do turno em curso (os mesmos limites aproximados da tela: 12h, 13h, 18h e meia-noite).
function fimDoTurno(agora: Date): Date {
  const fim = new Date(agora)
  const h = agora.getHours()
  const limite = h < 12 ? 12 : h < 13 ? 13 : h < 18 ? 18 : 24
  fim.setHours(limite, 0, 0, 0)
  return fim
}

// Em curso é o que vence no fim do período atual (turno, dia, semana, fim de semana ou mês): conta
// o período do calendário, desde a meia-noite, e não a hora em que o rex começa a avisar (8h).
function inicioDoPeriodo(l: Lembrete): Date {
  const d = new Date(l.quando)
  if (l.precisao === "turno") return d
  d.setHours(0, 0, 0, 0)
  if (l.precisao === "semana") d.setDate(d.getDate() - ((d.getDay() + 6) % 7))
  else if (l.precisao === "fim_de_semana" && d.getDay() === 0) d.setDate(d.getDate() - 1)
  else if (l.precisao === "mes") d.setDate(1)
  return d
}

export function horizonteDe(l: Lembrete, agora: Date): Horizonte {
  const vence = venceEm(l)
  if (l.precisao === "hora") {
    // Hora marcada que já chegou fica em curso até o fim do turno dela (a reunião das 11h, às 11h05);
    // só depois disso conta como vencida.
    const quando = new Date(l.quando)
    if (quando <= agora) return agora < fimDoTurno(quando) ? "curso" : "vencido"
  } else {
    if (vence <= agora) return "vencido"
    if (inicioDoPeriodo(l) <= agora) return "curso"
  }
  if (vence <= fimDoTurno(agora)) return "turno"
  const meiaNoite = new Date(agora)
  meiaNoite.setHours(24, 0, 0, 0)
  if (vence <= meiaNoite) return "hoje"
  const fimDeAmanha = new Date(meiaNoite)
  fimDeAmanha.setDate(fimDeAmanha.getDate() + 1)
  if (vence <= fimDeAmanha) return "amanha"
  const seteDias = new Date(meiaNoite)
  seteDias.setDate(seteDias.getDate() + 7)
  if (vence <= seteDias) return "semana"
  const fimDoMes = new Date(agora.getFullYear(), agora.getMonth() + 1, 1)
  // o fim da janela de mês é o último dia útil às 18h, sempre dentro do mês
  if (vence <= fimDoMes) return "mes"
  return "adiante"
}

// Dias desde o vencimento, no mínimo 1.
export const diasVencido = (vence: Date, agora: Date) => Math.max(1, Math.round((agora.getTime() - vence.getTime()) / 864e5))

// Uma linha da central: um lembrete, ou as ocorrências vencidas de uma mesma série recorrente
// juntas (a mais recente representa a série; a idade é a da mais antiga).
export type Linha = { lembrete: Lembrete; ids: string[]; maisAntigo: Date }

export function linhasDe(lembretes: Lembrete[], agora: Date): Linha[] {
  const ordenados = [...lembretes].sort((a, b) => venceEm(a).getTime() - venceEm(b).getTime())
  const linhas: Linha[] = []
  const porSerie = new Map<string, Linha>()
  for (const l of ordenados) {
    const serie = l.serie && horizonteDe(l, agora) === "vencido" ? l.serie : undefined
    const existente = serie ? porSerie.get(serie) : undefined
    if (existente) {
      existente.ids.push(l.id)
      existente.lembrete = l
      continue
    }
    const linha = { lembrete: l, ids: [l.id], maisAntigo: venceEm(l) }
    if (serie) porSerie.set(serie, linha)
    linhas.push(linha)
  }
  return linhas
}

// De cada série recorrente fica só o que pede atenção: as ocorrências vencidas (que viram a linha
// "×N" em Vencidos) e a próxima em aberto, na coluna do prazo dela. As seguintes, já criadas, somem
// até chegar a vez delas.
export function semOcorrenciasSeguintes(lembretes: Lembrete[], agora: Date): Lembrete[] {
  const proxima = new Map<string, Lembrete>()
  for (const l of lembretes) {
    if (!l.serie || horizonteDe(l, agora) === "vencido") continue
    const atual = proxima.get(l.serie)
    if (!atual || venceEm(l) < venceEm(atual)) proxima.set(l.serie, l)
  }
  return lembretes.filter((l) => !l.serie || horizonteDe(l, agora) === "vencido" || proxima.get(l.serie) === l)
}
