import { useCallback, useEffect, useRef, useState, type ReactNode } from "react"
import { Link } from "react-router-dom"
import {
  AlertTriangle, ArrowDownRight, ArrowRight, ArrowUpRight, Ban, Bike, Bus, Calendar, CheckCircle2,
  Clock, Loader, Play, RefreshCw, Route, Ship, Table2, BarChart3, UserX, Wallet, X,
} from "lucide-react"
import { Bar, BarChart, CartesianGrid, ResponsiveContainer, Tooltip, XAxis, YAxis } from "recharts"
import { api } from "../../api/client"
import { useTranslate } from "../../hooks/useTranslate"
import type { Departure, Overview, OverviewPeriod, TrendPoint } from "../../types/analytics"

const PERIODS: OverviewPeriod[] = ["7d", "30d", "12w", "12m"]
const REFRESH_MS = 60_000

// Chart colours: checked for colour blindness in this order, on white.
const BLUE = "#1d64d7"
const METHOD_COLORS = { cash: BLUE, mobile_money: "#f97316", card: "#0d9488", unknown: "#9ca3af" }
const TICKET_STATUSES = [
  { key: "checked_in", color: "#0aac23", icon: CheckCircle2 },
  { key: "active", color: BLUE, icon: Clock },
  { key: "missed", color: "#fbb315", icon: UserX },
  { key: "cancelled", color: "#9ca3af", icon: Ban },
] as const
const VEHICLE_ICONS: Record<string, typeof Bus> = { bus: Bus, bateau: Ship, moto: Bike }

/** Reads "2027-01-31" or "2027-01-31T08:30" as written, whatever the browser's time zone. */
function parseLocal(value: string): Date {
  const [date, time = "00:00"] = value.split("T")
  const [y, m, d] = date.split("-").map(Number)
  const [hh, mm] = time.split(":").map(Number)
  return new Date(y, m - 1, d, hh, mm)
}

/** Axis values from 0 to at least max, in steps of 1, 2 or 5 times a power of ten. */
function roundTicks(max: number): number[] {
  const rough = Math.max(max, 1) / 4
  const power = 10 ** Math.floor(Math.log10(rough))
  const step = ([1, 2, 5, 10].find((n) => n * power >= rough) ?? 10) * power
  return Array.from({ length: Math.ceil(Math.max(max, 1) / step) + 1 }, (_, i) => i * step)
}

function useFormat(locale: string) {
  const tag = locale === "ar" ? "ar-u-nu-latn" : locale === "fr" ? "fr-FR" : "en-US"
  return {
    money: (n: number) =>
      new Intl.NumberFormat(tag, {
        style: "currency", currency: "USD", currencyDisplay: "narrowSymbol",
        minimumFractionDigits: Number.isInteger(n) ? 0 : 2, maximumFractionDigits: 2,
      }).format(n),
    axis: (n: number) =>
      new Intl.NumberFormat(tag, { notation: n >= 10_000 ? "compact" : "standard", maximumFractionDigits: 1 }).format(n),
    number: (n: number) => new Intl.NumberFormat(tag).format(n),
    percent: (n: number) => new Intl.NumberFormat(tag, { style: "percent", maximumFractionDigits: 0 }).format(n),
    date: (value: string, options: Intl.DateTimeFormatOptions) =>
      new Intl.DateTimeFormat(tag, options).format(parseLocal(value)),
    clock: (iso: string) =>
      new Intl.DateTimeFormat(tag, { hour: "2-digit", minute: "2-digit", timeZone: "Africa/Lubumbashi" }).format(new Date(iso)),
  }
}
type Format = ReturnType<typeof useFormat>
type Translate = ReturnType<typeof useTranslate>["t"]

export default function OwnerDashboard() {
  const { t, locale } = useTranslate()
  const format = useFormat(locale)
  const [period, setPeriod] = useState<OverviewPeriod>("30d")
  const [data, setData] = useState<Overview | null>(null)
  const [loading, setLoading] = useState(true)
  const [failed, setFailed] = useState(false)
  const lastRequest = useRef(0)

  // Only the newest request may change the page: a slow answer for an older period is dropped.
  const load = useCallback(async (wanted: OverviewPeriod) => {
    const request = ++lastRequest.current
    try {
      const overview = await api.get<Overview>(`/analytics/overview?period=${wanted}`)
      if (request !== lastRequest.current) return
      setData(overview)
      setFailed(false)
    } catch {
      if (request !== lastRequest.current) return
      setFailed(true)
    }
    setLoading(false)
  }, [])

  useEffect(() => {
    // eslint-disable-next-line react-hooks/set-state-in-effect
    load(period)
    const timer = setInterval(() => {
      if (!document.hidden) load(period)
    }, REFRESH_MS)
    return () => clearInterval(timer)
  }, [load, period])

  const reload = () => {
    setLoading(true)
    load(period)
  }

  if (!data) {
    return failed && !loading ? (
      <div className="bg-white rounded-2xl border border-gray-200 py-20 px-6 text-center">
        <AlertTriangle className="h-10 w-10 text-amber-500 mx-auto mb-3" aria-hidden="true" />
        <p className="text-gray-700 mb-4" role="alert">{t("dashboard.loadError")}</p>
        <button onClick={reload} className="btn-primary">{t("dashboard.retry")}</button>
      </div>
    ) : (
      <div className="flex justify-center py-32" role="status" aria-label={t("common.loading")}>
        <Loader className="h-8 w-8 text-travel-500 animate-spin" aria-hidden="true" />
      </div>
    )
  }

  const day: Intl.DateTimeFormatOptions = { day: "numeric", month: "long", year: "numeric" }

  return (
    <div className="space-y-6">
      <header className="flex flex-wrap items-end justify-between gap-4">
        <div>
          <h1 className="text-2xl sm:text-3xl font-bold tracking-tight text-gray-900">{t("dashboard.title")}</h1>
          <p className="text-sm text-gray-600 mt-1">
            {t("dashboard.range", { from: format.date(data.start, day), to: format.date(data.today, day) })}
          </p>
        </div>
        <div className="flex flex-wrap items-center gap-3">
          <div role="group" aria-label={t("dashboard.period")} className="flex bg-white rounded-xl border border-gray-200 p-1 shadow-sm">
            {PERIODS.map((p) => (
              <button
                key={p}
                aria-pressed={p === period}
                onClick={() => {
                  if (p === period) return
                  setLoading(true)
                  setPeriod(p)
                }}
                className={`px-2.5 sm:px-3 py-1.5 rounded-lg text-xs sm:text-sm font-medium whitespace-nowrap transition ${
                  p === period ? "bg-gray-900 text-white" : "text-gray-600 hover:bg-gray-100"
                }`}
              >
                {t(`dashboard.period${p}`)}
              </button>
            ))}
          </div>
          <button
            onClick={reload}
            title={t("dashboard.refresh")}
            className="flex items-center gap-2 text-xs text-gray-600 hover:text-gray-900 transition"
          >
            <RefreshCw className={`h-4 w-4 ${loading ? "animate-spin" : ""}`} aria-hidden="true" />
            {t("dashboard.updatedAt", { time: format.clock(data.updated_at) })}
          </button>
        </div>
      </header>

      {failed && (
        <p role="alert" className="bg-red-50 border border-red-200 text-red-800 px-4 py-3 rounded-xl text-sm">
          {t("dashboard.staleError", { time: format.clock(data.updated_at) })}
        </p>
      )}

      <Alerts data={data} t={t} format={format} />

      <div className={`space-y-6 transition-opacity ${loading ? "opacity-50" : ""}`} aria-busy={loading}>
        <div className="grid grid-cols-1 lg:grid-cols-3 gap-6">
          <CollectedCard data={data} t={t} format={format} />
          <div className="grid sm:grid-cols-3 lg:grid-cols-1 gap-4">
            <Tile label={t("dashboard.toCollect")} value={format.money(data.to_collect)}>
              <p>{t("dashboard.toCollectHint", { count: format.number(data.to_collect_tickets) })}</p>
            </Tile>
            <Tile label={t("dashboard.booked")} value={format.number(data.booked)}>
              <Delta now={data.booked} before={data.booked_before} t={t} format={format} />
              <p className="mt-1">{t("dashboard.bookedHint")}</p>
            </Tile>
            <Tile
              label={t("dashboard.occupancy")}
              value={data.seats_offered > 0 ? format.percent(data.seats_filled / data.seats_offered) : "–"}
            >
              {data.seats_offered > 0 ? (
                <>
                  <Meter value={data.seats_filled / data.seats_offered} />
                  <p className="mt-2">
                    {t("dashboard.occupancyHint", {
                      filled: format.number(data.seats_filled), seats: format.number(data.seats_offered),
                    })}
                  </p>
                </>
              ) : (
                <p>{t("dashboard.occupancyNone")}</p>
              )}
            </Tile>
          </div>
        </div>

        <div className="grid grid-cols-1 lg:grid-cols-3 gap-6 items-start">
          <Departures data={data} t={t} format={format} onChanged={() => load(period)} />
          <div className="space-y-6">
            <Methods data={data} t={t} format={format} />
            <Tickets data={data} t={t} format={format} />
          </div>
        </div>

        <div className="grid grid-cols-1 lg:grid-cols-3 gap-6 items-start">
          <TopRoutes data={data} t={t} format={format} />
          <nav className="bg-white rounded-2xl border border-gray-200 shadow-sm divide-y divide-gray-100">
            <FleetLink to="/owner/buses" icon={Bus} label={t("dashboard.vehicles")}
              value={`${format.number(data.fleet.active_vehicles)} / ${format.number(data.fleet.vehicles)}`} />
            <FleetLink to="/owner/routes" icon={Route} label={t("dashboard.activeRoutes")} value={format.number(data.fleet.routes)} />
            <FleetLink to="/owner/journeys" icon={Calendar} label={t("dashboard.upcoming")} value={format.number(data.fleet.upcoming)} />
          </nav>
        </div>
      </div>
    </div>
  )
}

interface SectionProps {
  data: Overview
  t: Translate
  format: Format
}

function Card({ title, action, className = "", children }: {
  title: string
  action?: ReactNode
  className?: string
  children: ReactNode
}) {
  return (
    <section className={`bg-white rounded-2xl border border-gray-200 shadow-sm p-5 sm:p-6 min-w-0 ${className}`}>
      <div className="flex items-center justify-between gap-3 mb-4">
        <h2 className="font-semibold text-gray-900">{title}</h2>
        {action}
      </div>
      {children}
    </section>
  )
}

function Tile({ label, value, children }: { label: string; value: string; children: ReactNode }) {
  return (
    <section className="bg-white rounded-2xl border border-gray-200 shadow-sm p-5 flex flex-col justify-center">
      <h2 className="text-sm text-gray-600">{label}</h2>
      <p className="text-2xl font-semibold text-gray-900 mt-1 mb-1.5">{value}</p>
      <div className="text-xs text-gray-500">{children}</div>
    </section>
  )
}

/** Share of seats taken. The text beside it gives the same value. */
function Meter({ value }: { value: number }) {
  return (
    <div className="h-2 rounded-full bg-ocean-100 overflow-hidden" aria-hidden="true">
      <div className="h-full rounded-full" style={{ width: `${Math.min(100, value * 100)}%`, backgroundColor: BLUE }} />
    </div>
  )
}

function Delta({ now, before, t, format }: { now: number; before: number; t: Translate; format: Format }) {
  if (before <= 0) return <p className="text-xs text-gray-500">{t("dashboard.noPrevious")}</p>
  const change = (now - before) / before
  const up = change >= 0
  const Icon = up ? ArrowUpRight : ArrowDownRight
  return (
    <p className="flex flex-wrap items-center gap-x-1.5 text-xs text-gray-500">
      <span className={`inline-flex items-center gap-0.5 font-semibold ${up ? "text-green-700" : "text-red-700"}`} dir="ltr">
        <Icon className="h-3.5 w-3.5" aria-hidden="true" />
        {up ? "+" : "−"}{format.percent(Math.abs(change))}
      </span>
      {t("dashboard.vsPrevious")}
    </p>
  )
}

function Alerts({ data, t, format }: SectionProps) {
  const alerts = [
    data.overdue_journeys > 0 && {
      to: "/owner/journeys", icon: Clock,
      text: t("dashboard.alertOverdue", { count: format.number(data.overdue_journeys) }),
    },
    data.to_collect_soon > 0 && {
      to: "/owner/passengers", icon: Wallet,
      text: t("dashboard.alertUnpaid", { amount: format.money(data.to_collect_soon) }),
    },
    data.fleet.upcoming === 0 && { to: "/owner/journeys", icon: Calendar, text: t("dashboard.alertNoJourneys") },
  ].filter((a) => a !== false)
  if (alerts.length === 0) return null
  return (
    <ul className="grid md:grid-cols-2 gap-3">
      {alerts.map((a) => (
        <li key={a.text}>
          <Link
            to={a.to}
            className="h-full flex items-center gap-3 bg-amber-50 border border-amber-200 text-amber-900 rounded-xl px-4 py-3 text-sm font-medium hover:bg-amber-100 transition"
          >
            <a.icon className="h-4 w-4 shrink-0 text-amber-600" aria-hidden="true" />
            <span className="flex-1">{a.text}</span>
            <ArrowRight className="h-4 w-4 shrink-0 rtl:rotate-180" aria-hidden="true" />
          </Link>
        </li>
      ))}
    </ul>
  )
}

function CollectedCard({ data, t, format }: SectionProps) {
  const [asTable, setAsTable] = useState(false)
  const monthly = data.trend.length === 12 && data.trend[0].start.endsWith("-01") && data.trend[1].start.endsWith("-01")

  const name = (p: TrendPoint, long = false) => {
    if (monthly) return format.date(p.start, long ? { month: "long", year: "numeric" } : { month: "short" })
    const options: Intl.DateTimeFormatOptions = long
      ? { weekday: p.start === p.end ? "long" : undefined, day: "numeric", month: "long" }
      : { day: "numeric", month: "short" }
    const first = format.date(p.start, options)
    return long && p.start !== p.end ? `${first} – ${format.date(p.end, options)}` : first
  }

  const ticks = roundTicks(Math.max(...data.trend.map((p) => p.amount)))
  const Icon = asTable ? BarChart3 : Table2
  return (
    <section className="lg:col-span-2 min-w-0 bg-white rounded-2xl border border-gray-200 shadow-sm p-5 sm:p-6">
      <div className="flex items-start justify-between gap-3">
        <div>
          <h2 className="text-sm text-gray-600">{t("dashboard.collected")}</h2>
          <p className="text-4xl sm:text-5xl font-semibold tracking-tight text-gray-900 my-1">{format.money(data.collected)}</p>
          <Delta now={data.collected} before={data.collected_before} t={t} format={format} />
          <p className="text-xs text-gray-500 mt-1">{t("dashboard.collectedHint")}</p>
        </div>
        <button
          onClick={() => setAsTable(!asTable)}
          className="flex items-center gap-1.5 text-xs font-medium text-gray-600 hover:text-gray-900 border border-gray-200 rounded-lg px-2.5 py-1.5 transition shrink-0"
        >
          <Icon className="h-3.5 w-3.5" aria-hidden="true" />
          <span className="sr-only sm:not-sr-only">{t(asTable ? "dashboard.showChart" : "dashboard.showTable")}</span>
        </button>
      </div>

      {asTable ? (
        <div className="mt-5 h-64 overflow-y-auto" tabIndex={0}>
          <table className="w-full text-sm tabular-nums">
            <thead className="sticky top-0 bg-white text-xs text-gray-500">
              <tr>
                <th className="text-start font-medium py-2">{t("dashboard.date")}</th>
                <th className="text-end font-medium py-2">{t("dashboard.paidTickets")}</th>
                <th className="text-end font-medium py-2 pe-2">{t("dashboard.amount")}</th>
              </tr>
            </thead>
            <tbody className="divide-y divide-gray-100">
              {[...data.trend].reverse().map((p) => (
                <tr key={p.start}>
                  <td className="py-2 text-gray-700">{name(p, true)}</td>
                  <td className="py-2 text-end text-gray-700">{format.number(p.tickets)}</td>
                  <td className="py-2 pe-2 text-end font-medium text-gray-900">{format.money(p.amount)}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      ) : data.collected === 0 ? (
        <p className="mt-5 h-64 flex items-center justify-center text-sm text-gray-500 bg-gray-50 rounded-xl">{t("dashboard.noSales")}</p>
      ) : (
        <div className="mt-5 h-64" dir="ltr">
          <ResponsiveContainer width="100%" height="100%">
            <BarChart data={data.trend} margin={{ top: 8, right: 0, bottom: 0, left: 0 }} accessibilityLayer>
              <CartesianGrid vertical={false} stroke="#eceef1" />
              <XAxis
                dataKey="start" tickFormatter={(start: string) => name({ start, end: start, amount: 0, tickets: 0 })}
                tick={{ fontSize: 12, fill: "#6b7280" }} tickLine={false} axisLine={{ stroke: "#d1d5db" }} minTickGap={16}
              />
              <YAxis
                tickFormatter={format.axis} width={44} ticks={ticks} domain={[0, ticks[ticks.length - 1]]}
                tick={{ fontSize: 12, fill: "#6b7280" }} tickLine={false} axisLine={false}
              />
              <Tooltip
                cursor={{ fill: "#f3f4f6" }}
                content={({ active, payload }) => {
                  const p = payload?.[0]?.payload as TrendPoint | undefined
                  if (!active || !p) return null
                  return (
                    <div className="bg-white border border-gray-200 rounded-xl shadow-lg px-3 py-2 text-xs text-gray-600">
                      <p className="text-base font-semibold text-gray-900">{format.money(p.amount)}</p>
                      <p>{t("dashboard.ticketCount", { count: format.number(p.tickets) })}</p>
                      <p>{name(p, true)}</p>
                    </div>
                  )
                }}
              />
              <Bar dataKey="amount" fill={BLUE} radius={[4, 4, 0, 0]} maxBarSize={24} isAnimationActive={false} />
            </BarChart>
          </ResponsiveContainer>
        </div>
      )}
    </section>
  )
}

function Departures({ data, t, format, onChanged }: SectionProps & { onChanged: () => Promise<void> }) {
  const [busy, setBusy] = useState<string | null>(null)
  const [confirming, setConfirming] = useState<string | null>(null)
  const [error, setError] = useState<string | null>(null)

  const setStatus = async (id: string, status: "boarding" | "cancelled") => {
    setBusy(id)
    setError(null)
    try {
      await api.put(`/journeys/${id}/status`, { status })
      setConfirming(null)
      await onChanged()
    } catch (err) {
      setError(t("dashboard.actionError", { error: (err as Error).message }))
    } finally {
      setBusy(null)
    }
  }

  const tomorrow = parseLocal(data.today)
  tomorrow.setDate(tomorrow.getDate() + 1)
  const dayName = (d: Departure) => {
    const date = d.departs_at.split("T")[0]
    if (date === data.today) return t("dashboard.today")
    if (parseLocal(date).getTime() === tomorrow.getTime()) return t("dashboard.tomorrow")
    return format.date(date, { weekday: "short", day: "numeric", month: "short" })
  }

  return (
    <Card
      title={t("dashboard.departures")}
      className="lg:col-span-2"
      action={
        <Link to="/owner/journeys" className="text-sm font-medium text-ocean-700 hover:underline">{t("dashboard.seeAll")}</Link>
      }
    >
      {error && <p role="alert" className="bg-red-50 border border-red-200 text-red-800 px-3 py-2 rounded-lg text-sm mb-3">{error}</p>}
      {data.departures.length === 0 ? (
        <div className="py-10 text-center">
          <p className="text-sm text-gray-500 mb-4">{t("dashboard.noDepartures")}</p>
          <Link to="/owner/journeys" className="btn-secondary text-sm">{t("dashboard.planJourney")}</Link>
        </div>
      ) : (
        <ul className="divide-y divide-gray-100">
          {data.departures.map((d) => {
            const Vehicle = VEHICLE_ICONS[d.vehicle_type] ?? Bus
            return (
              <li key={d.id} className="py-3.5 first:pt-0 last:pb-0">
                <div className="flex flex-wrap items-center gap-x-4 gap-y-3">
                  <div className="w-20 shrink-0">
                    <p className="text-lg font-semibold text-gray-900 leading-tight">{d.departs_at.split("T")[1]}</p>
                    <p className="text-xs text-gray-500">{dayName(d)}</p>
                  </div>
                  <div className="flex-1 min-w-[9rem]">
                    <p className="flex flex-wrap items-center gap-x-1.5 text-sm font-medium text-gray-900">
                      {d.origin}
                      <ArrowRight className="h-3.5 w-3.5 text-gray-400 rtl:rotate-180" aria-hidden="true" />
                      {d.destination}
                    </p>
                    <p className="flex flex-wrap items-center gap-x-2 text-xs text-gray-500 mt-0.5">
                      {d.late && (
                        <Badge className="bg-amber-100 text-amber-900" icon={AlertTriangle}>{t("dashboard.late")}</Badge>
                      )}
                      <span className="inline-flex items-center gap-1"><Vehicle className="h-3.5 w-3.5" aria-hidden="true" />{d.vehicle}</span>
                      {d.to_collect > 0 && (
                        <span className="text-amber-800 font-medium">{t("dashboard.toPay", { amount: format.money(d.to_collect) })}</span>
                      )}
                    </p>
                  </div>
                  <div className="w-28 shrink-0">
                    <p className="text-xs text-gray-600 mb-1">
                      {d.booked >= d.seats ? `${t("dashboard.full")} · ${format.number(d.seats)}` : t("dashboard.seats", { booked: d.booked, seats: d.seats })}
                    </p>
                    <Meter value={d.booked / d.seats} />
                  </div>
                  <div className="flex items-center gap-2 sm:w-36 sm:justify-end">
                    {d.status === "boarding" && (
                      <Badge className="bg-ocean-50 text-ocean-800" icon={Play}>{t("dashboard.boarding")}</Badge>
                    )}
                    {d.status === "scheduled" && (
                      <button
                        onClick={() => setStatus(d.id, "boarding")}
                        disabled={busy !== null}
                        className="inline-flex items-center gap-1 text-xs font-medium px-2.5 py-1.5 rounded-lg bg-gray-900 text-white hover:bg-gray-700 transition disabled:opacity-50"
                      >
                        {busy === d.id && confirming !== d.id && <Loader className="h-3 w-3 animate-spin" aria-hidden="true" />}
                        {t("dashboard.board")}
                      </button>
                    )}
                    {d.status === "scheduled" && (
                      <button
                        onClick={() => setConfirming(confirming === d.id ? null : d.id)}
                        disabled={busy !== null}
                        aria-expanded={confirming === d.id}
                        aria-label={t("dashboard.cancel")}
                        title={t("dashboard.cancel")}
                        className="p-1.5 rounded-lg text-gray-500 hover:text-red-700 hover:bg-red-50 transition disabled:opacity-50"
                      >
                        <X className="h-4 w-4" aria-hidden="true" />
                      </button>
                    )}
                  </div>
                </div>
                {confirming === d.id && (
                  <div className="mt-3 flex flex-wrap items-center gap-3 bg-red-50 border border-red-200 rounded-xl px-4 py-3 text-sm text-red-900">
                    <p className="flex-1 min-w-[12rem]">{t("dashboard.confirmCancel", { count: format.number(d.booked) })}</p>
                    <button
                      onClick={() => setStatus(d.id, "cancelled")}
                      disabled={busy !== null}
                      className="text-xs font-medium px-3 py-1.5 rounded-lg bg-red-700 text-white hover:bg-red-800 transition disabled:opacity-50"
                    >
                      {t("dashboard.confirmYes")}
                    </button>
                    <button onClick={() => setConfirming(null)} className="text-xs font-medium px-3 py-1.5 rounded-lg bg-white border border-red-200 hover:bg-red-100 transition">
                      {t("dashboard.confirmNo")}
                    </button>
                  </div>
                )}
              </li>
            )
          })}
        </ul>
      )}
    </Card>
  )
}

function Badge({ icon: Icon, className, children }: { icon: typeof Bus; className: string; children: ReactNode }) {
  return (
    <span className={`inline-flex items-center gap-1 text-xs font-medium px-2 py-0.5 rounded-full whitespace-nowrap ${className}`}>
      <Icon className="h-3 w-3" aria-hidden="true" />
      {children}
    </span>
  )
}

/** One whole split into parts. The list under it names every part, so the bar is decorative. */
function SplitBar({ parts }: { parts: { key: string; value: number; color: string }[] }) {
  return (
    <div className="flex gap-0.5 h-2 mb-4" aria-hidden="true">
      {parts.filter((p) => p.value > 0).map((p) => (
        <div key={p.key} className="rounded-full min-w-[4px]" style={{ flexGrow: p.value, flexBasis: 0, backgroundColor: p.color }} />
      ))}
    </div>
  )
}

function Methods({ data, t, format }: SectionProps) {
  return (
    <Card title={t("dashboard.methods")}>
      {data.methods.length === 0 ? (
        <p className="text-sm text-gray-500">{t("dashboard.noSales")}</p>
      ) : (
        <>
          <SplitBar parts={data.methods.map((m) => ({ key: m.method, value: m.amount, color: METHOD_COLORS[m.method] }))} />
          <ul className="space-y-2.5 text-sm">
            {data.methods.map((m) => (
              <li key={m.method} className="flex items-center gap-2.5">
                <span className="w-2.5 h-2.5 rounded-sm shrink-0" style={{ backgroundColor: METHOD_COLORS[m.method] }} aria-hidden="true" />
                <span className="flex-1 text-gray-700">{t(`dashboard.method_${m.method}`)}</span>
                <span className="font-medium text-gray-900 tabular-nums">{format.money(m.amount)}</span>
                <span className="w-11 text-end text-xs text-gray-500 tabular-nums">
                  {data.collected > 0 ? format.percent(m.amount / data.collected) : "–"}
                </span>
              </li>
            ))}
          </ul>
        </>
      )}
    </Card>
  )
}

function Tickets({ data, t, format }: SectionProps) {
  const total = TICKET_STATUSES.reduce((sum, s) => sum + data.tickets[s.key], 0)
  return (
    <Card title={t("dashboard.tickets")}>
      {total === 0 ? (
        <p className="text-sm text-gray-500">{t("dashboard.noTickets")}</p>
      ) : (
        <>
          <SplitBar parts={TICKET_STATUSES.map((s) => ({ key: s.key, value: data.tickets[s.key], color: s.color }))} />
          <ul className="space-y-2.5 text-sm">
            {TICKET_STATUSES.map((s) => (
              <li key={s.key} className="flex items-center gap-2.5">
                <s.icon className="h-4 w-4 shrink-0" style={{ color: s.color }} aria-hidden="true" />
                <span className="flex-1 text-gray-700">{t(`dashboard.ticket_${s.key}`)}</span>
                <span className="font-medium text-gray-900 tabular-nums">{format.number(data.tickets[s.key])}</span>
                <span className="w-11 text-end text-xs text-gray-500 tabular-nums">{format.percent(data.tickets[s.key] / total)}</span>
              </li>
            ))}
          </ul>
        </>
      )}
    </Card>
  )
}

function TopRoutes({ data, t, format }: SectionProps) {
  const best = Math.max(1, ...data.routes.map((r) => r.amount))
  return (
    <Card title={t("dashboard.routes")} className="lg:col-span-2">
      {data.routes.length === 0 ? (
        <p className="text-sm text-gray-500">{t("dashboard.noSales")}</p>
      ) : (
        <ol className="space-y-4">
          {data.routes.map((r) => (
            <li key={r.id}>
              <div className="flex items-baseline justify-between gap-3 text-sm mb-1.5">
                <span className="text-gray-900 font-medium min-w-0">
                  {r.origin} <ArrowRight className="inline h-3.5 w-3.5 text-gray-400 rtl:rotate-180" aria-hidden="true" /> {r.destination}
                  <span className="text-xs font-normal text-gray-500 ms-2">{t("dashboard.ticketCount", { count: format.number(r.tickets) })}</span>
                </span>
                <span className="font-semibold text-gray-900 tabular-nums">{format.money(r.amount)}</span>
              </div>
              <div className="h-2.5 rounded-e min-w-[2px]" style={{ width: `${(r.amount / best) * 100}%`, backgroundColor: BLUE }} aria-hidden="true" />
            </li>
          ))}
        </ol>
      )}
    </Card>
  )
}

function FleetLink({ to, icon: Icon, label, value }: { to: string; icon: typeof Bus; label: string; value: string }) {
  return (
    <Link to={to} className="flex items-center gap-3 px-5 py-4 hover:bg-gray-50 transition first:rounded-t-2xl last:rounded-b-2xl">
      <span className="w-9 h-9 rounded-xl bg-travel-50 text-travel-700 flex items-center justify-center">
        <Icon className="h-4 w-4" aria-hidden="true" />
      </span>
      <span className="flex-1 text-sm text-gray-700">{label}</span>
      <span className="text-lg font-semibold text-gray-900" dir="ltr">{value}</span>
    </Link>
  )
}
