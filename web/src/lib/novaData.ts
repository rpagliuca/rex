import type { Lembrete, PrecisaoLembrete } from "@/api/cliente"
import { venceEm } from "@/lib/centralDeLembretes"

// Destinos de "Alterar data", contados do agora: o lembrete vai para a janela escolhida (turno, dia,
// semana ou mês) e vira dessa precisão. Cada destino cai em Antecipar ou Adiar conforme o novo fim
// fica antes ou depois do prazo atual; o destino que dá no mesmo prazo não aparece.
export type Destino = { id: string; nome: string; precisao: PrecisaoLembrete; quando: Date; fim: Date }

// Limites aproximados dos turnos (os mesmos da tela): manhã até 12h, almoço até 13h, tarde até 18h,
// noite até meia-noite.
const limitesDosTurnos = [0, 12, 13, 18, 24]

function comHora(d: Date, h: number): Date {
  const r = new Date(d)
  r.setHours(h, 0, 0, 0)
  return r
}

function maisDias(d: Date, n: number): Date {
  const r = new Date(d)
  r.setDate(r.getDate() + n)
  return r
}

// Início e fim do turno em curso e do seguinte (o da noite passa para a manhã de amanhã).
function turnos(agora: Date): { atual: [Date, Date]; seguinte: [Date, Date] } {
  const h = agora.getHours()
  const i = limitesDosTurnos.findIndex((l, k) => h >= l && h < limitesDosTurnos[k + 1])
  const atual: [Date, Date] = [comHora(agora, limitesDosTurnos[i]), comHora(agora, limitesDosTurnos[i + 1])]
  const seguinte: [Date, Date] =
    i + 2 < limitesDosTurnos.length
      ? [atual[1], comHora(agora, limitesDosTurnos[i + 2])]
      : [comHora(maisDias(agora, 1), 0), comHora(maisDias(agora, 1), 12)]
  return { atual, seguinte }
}

// Semana de trabalho de segunda 8h a sexta 18h; no sábado e no domingo, "esta semana" já é a seguinte.
function semana(d: Date): [Date, Date] {
  const dia = d.getDay()
  const segunda = maisDias(d, dia === 0 ? 1 : dia === 6 ? 2 : 1 - dia)
  return [comHora(segunda, 8), comHora(maisDias(segunda, 4), 18)]
}

// O fim da janela de mês é o último dia útil às 18h; para comparar prazos basta o último dia às 18h.
function mes(ano: number, m: number): [Date, Date] {
  return [new Date(ano, m, 1, 0, 0, 0, 0), new Date(ano, m + 1, 0, 18, 0, 0, 0)]
}

export function destinos(agora: Date): Destino[] {
  const { atual, seguinte } = turnos(agora)
  const amanha = maisDias(agora, 1)
  const fimDoFimDeSemana = agora.getDay() === 0 || agora.getDay() === 6
  const [iniSemana, fimSemana] = semana(agora)
  const [iniProxima, fimProxima] = semana(maisDias(iniSemana, 7))
  const [iniMes, fimMes] = mes(agora.getFullYear(), agora.getMonth())
  const [iniProximoMes, fimProximoMes] = mes(agora.getFullYear(), agora.getMonth() + 1)
  const lista: Destino[] = [
    { id: "turno", nome: "Este turno", precisao: "turno", quando: atual[0], fim: atual[1] },
    { id: "proximo_turno", nome: "Próximo turno", precisao: "turno", quando: seguinte[0], fim: seguinte[1] },
    { id: "hoje", nome: "Hoje", precisao: "dia", quando: comHora(agora, 0), fim: comHora(amanha, 0) },
    { id: "amanha", nome: "Amanhã", precisao: "dia", quando: comHora(amanha, 0), fim: comHora(maisDias(agora, 2), 0) },
    { id: "semana", nome: fimDoFimDeSemana ? "Semana que vem" : "Esta semana", precisao: "semana", quando: iniSemana, fim: fimSemana },
    { id: "proxima_semana", nome: fimDoFimDeSemana ? "Daqui a 2 semanas" : "Próxima semana", precisao: "semana", quando: iniProxima, fim: fimProxima },
    { id: "mes", nome: "Este mês", precisao: "mes", quando: iniMes, fim: fimMes },
    { id: "proximo_mes", nome: "Próximo mês", precisao: "mes", quando: iniProximoMes, fim: fimProximoMes },
  ]
  // A semana corrente que já acabou (sexta depois das 18h) e o mês que já passou do último dia útil
  // ficam de fora: o lembrete já nasceria vencido.
  return lista.filter((d) => d.fim > agora)
}

// Separa os destinos em antecipar (o novo prazo vem antes do atual) e adiar (vem depois). Vencido,
// tudo é adiar. Uma hora de diferença conta como o mesmo prazo (os limites exatos são da instalação).
export function separar(l: Lembrete, agora: Date): { antecipar: Destino[]; adiar: Destino[] } {
  const vence = venceEm(l).getTime()
  const folga = 60 * 60 * 1000
  const todos = destinos(agora)
  return {
    antecipar: todos.filter((d) => d.fim.getTime() < vence - folga),
    adiar: todos.filter((d) => d.fim.getTime() > vence + folga),
  }
}
