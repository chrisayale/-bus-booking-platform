import { useEffect, useState } from "react"
import { api } from "../../api/client"
import type { Bus, Route, Journey } from "../../types"
import { Plus, Calendar } from "lucide-react"
import { routeClassPrice } from "../../lib/classPrices"
import { useTranslate } from "../../hooks/useTranslate"

export default function Journeys() {
  const { t } = useTranslate()
  const [journeys, setJourneys] = useState<Journey[]>([])
  const [buses, setBuses] = useState<Bus[]>([])
  const [routes, setRoutes] = useState<Route[]>([])
  const [showForm, setShowForm] = useState(false)
  const [form, setForm] = useState({
    route_id: "", bus_id: "", departure_date: "", departure_time: "",
    arrival_date: "", arrival_time: "",
    // Prices typed for this boat journey only; the others come from the route
    class_prices: {} as Record<string, string>,
  })

  useEffect(() => {
    Promise.all([
      api.get<any>("/journeys"),
      api.get<any>("/buses"),
      api.get<any>("/routes"),
    ]).then(([j, b, r]) => {
      setJourneys(Array.isArray(j) ? j : [])
      setBuses((Array.isArray(b) ? b : []).filter((x) => x.is_active))
      setRoutes(Array.isArray(r) ? r : [])
    }).catch(console.error)
  }, [])

  const createJourney = async (e: React.FormEvent) => {
    e.preventDefault()
    try {
      const payload: any = {
        route_id: form.route_id,
        bus_id: form.bus_id,
        departure_date: form.departure_date,
        departure_time: form.departure_time,
        arrival_date: form.arrival_date,
        arrival_time: form.arrival_time,
      }

      // If selected bus is a bateau, include class prices
      const selectedBus = buses.find(b => b.id === form.bus_id)
      if (selectedBus && selectedBus.vehicle_type === "bateau") {
        payload.class_prices = Object.fromEntries(
          Object.entries(form.class_prices).filter(([, p]) => parseFloat(p) > 0).map(([id, p]) => [id, parseFloat(p)])
        )
      }

      await api.post("/journeys", payload)
      const updated = await api.get<any>("/journeys")
      setJourneys(Array.isArray(updated) ? updated : [])
      setShowForm(false)
      // Reset form including class prices
      setForm({
        route_id: "", bus_id: "", departure_date: "", departure_time: "",
        arrival_date: "", arrival_time: "",
        class_prices: {},
      })
    } catch (err) {
      alert((err as Error).message)
    }
  }

  const updateStatus = async (id: string, status: string) => {
    try {
      await api.patch(`/journeys/${id}/status`, { status })
      setJourneys(journeys.map((j) => (j.id === id ? { ...j, status: status as Journey["status"] } : j)))
    } catch (err) {
      alert((err as Error).message)
    }
  }

  const handleBusChange = (busId: string) => setForm((prev) => ({ ...prev, bus_id: busId, class_prices: {} }))

  // A boat route only accepts boats
  const busesFor = (routeId: string) =>
    routes.find((r) => r.id === routeId)?.vehicle_type === "bateau" ? buses.filter((b) => b.vehicle_type === "bateau") : buses

  const handleRouteChange = (routeId: string) => setForm((prev) => {
    const keepBus = busesFor(routeId).some((b) => b.id === prev.bus_id)
    return { ...prev, route_id: routeId, bus_id: keepBus ? prev.bus_id : "", class_prices: {} }
  })

  const statusColors: Record<string, string> = {
    scheduled: "bg-yellow-100 text-yellow-700",
    boarding: "bg-blue-100 text-blue-700",
    departed: "bg-purple-100 text-purple-700",
    completed: "bg-green-100 text-green-700",
    cancelled: "bg-red-100 text-red-700",
  }

  const getStatusLabel = (status: string) => {
    return t(`journeys.status.${status}`) || status
  }

  const getActionLabel = (action: string) => {
    return t(`journeys.actions.${action}`) || action
  }

  // Get selected bus for form
  const selectedBus = buses.find(b => b.id === form.bus_id)
  const isBateau = selectedBus && selectedBus.vehicle_type === "bateau"
  const selectedRoute = routes.find((r) => r.id === form.route_id)
  const busClasses = isBateau && selectedBus.classes ? selectedBus.classes : []

  return (
    <div>
      <div className="flex items-center justify-between mb-6">
        <h1 className="text-2xl font-bold">{t("nav.journeys")}</h1>
        <button onClick={() => setShowForm(true)}
          className="flex items-center gap-2 bg-blue-600 text-white px-4 py-2 rounded-lg text-sm font-medium hover:bg-blue-700 transition">
          <Plus className="h-4 w-4" /> {t("journeys.scheduleJourney")}
        </button>
      </div>

      {showForm && (
        <form onSubmit={createJourney} className="bg-white p-6 rounded-xl border border-gray-200 mb-6 space-y-4">
          <div className="grid md:grid-cols-2 gap-4">
            <select id="journey-route" name="route_id" required value={form.route_id} onChange={(e) => handleRouteChange(e.target.value)}
              className="px-3 py-2 border border-gray-300 rounded-lg outline-none focus:ring-2 focus:ring-blue-500">
              <option value="">{t("journeys.selectRoute")}</option>
              {routes?.map((r) => <option key={r.id} value={r.id}>{r.name} ({r.origin}→{r.destination})</option>)}
            </select>
            <select id="journey-bus" name="bus_id" required value={form.bus_id} onChange={(e) => handleBusChange(e.target.value)}
              className="px-3 py-2 border border-gray-300 rounded-lg outline-none focus:ring-2 focus:ring-blue-500">
              <option value="">{t("journeys.selectBus")}</option>
              {busesFor(form.route_id).map((b) => <option key={b.id} value={b.id}>{b.registration_number} ({b.capacity} {t("common.seats")})</option>)}
            </select>
            <div>
              <label htmlFor="journey-dep-date" className="text-xs text-gray-500">{t("journeys.departureDate")}</label>
              <input id="journey-dep-date" name="departure_date" type="date" required value={form.departure_date} onChange={(e) => setForm({ ...form, departure_date: e.target.value })}
                className="mt-1 w-full px-3 py-2 border border-gray-300 rounded-lg outline-none focus:ring-2 focus:ring-blue-500" />
            </div>
            <div>
              <label htmlFor="journey-dep-time" className="text-xs text-gray-500">{t("journeys.departureTime")}</label>
              <input id="journey-dep-time" name="departure_time" type="time" required value={form.departure_time} onChange={(e) => setForm({ ...form, departure_time: e.target.value })}
                className="mt-1 w-full px-3 py-2 border border-gray-300 rounded-lg outline-none focus:ring-2 focus:ring-blue-500" />
            </div>
            <div>
              <label htmlFor="journey-arr-date" className="text-xs text-gray-500">{t("journeys.arrivalDate")}</label>
              <input id="journey-arr-date" name="arrival_date" type="date" required value={form.arrival_date} onChange={(e) => setForm({ ...form, arrival_date: e.target.value })}
                className="mt-1 w-full px-3 py-2 border border-gray-300 rounded-lg outline-none focus:ring-2 focus:ring-blue-500" />
            </div>
            <div>
              <label htmlFor="journey-arr-time" className="text-xs text-gray-500">{t("journeys.arrivalTime")}</label>
              <input id="journey-arr-time" name="arrival_time" type="time" required value={form.arrival_time} onChange={(e) => setForm({ ...form, arrival_time: e.target.value })}
                className="mt-1 w-full px-3 py-2 border border-gray-300 rounded-lg outline-none focus:ring-2 focus:ring-blue-500" />
            </div>
          </div>

          {isBateau && busClasses.length === 0 && (
            <p className="text-amber-700 bg-amber-50 border border-amber-200 rounded-lg p-3 text-sm">{t("journeys.boatWithoutClass")}</p>
          )}

          {/* Class Prices for Bateau */}
          {isBateau && selectedRoute && busClasses.length > 0 && (
            <div className="border-t pt-4 space-y-4">
              <div className="flex items-center justify-between">
                <h4 className="font-medium text-gray-800">{t("journeys.classPrices")}</h4>
                <span className="text-xs text-gray-500">{t("journeys.classPricesHint")}</span>
              </div>
              {busClasses.map((cls) => {
                const defaultPrice = routeClassPrice(selectedRoute, cls.name) || cls.price
                return (
                  <div key={cls.id} className="flex flex-wrap items-center gap-4 p-3 bg-gray-50 rounded-lg">
                    <div className="min-w-[150px]">
                      <p className="font-medium text-gray-700">{cls.name}</p>
                      <p className={`text-xs ${defaultPrice > 0 ? "text-gray-500" : "text-amber-700"}`}>
                        {defaultPrice > 0 ? `${t("journeys.routePrice")} : ${defaultPrice} USD` : t("journeys.noRoutePrice")}
                      </p>
                    </div>
                    <input
                      type="number"
                      step="0.01"
                      min="0.01"
                      required={!(defaultPrice > 0)}
                      aria-label={cls.name}
                      value={form.class_prices[cls.id] ?? ""}
                      onChange={(e) => setForm((prev) => ({ ...prev, class_prices: { ...prev.class_prices, [cls.id]: e.target.value } }))}
                      placeholder={defaultPrice > 0 ? String(defaultPrice) : t("journeys.classPricePlaceholder")}
                      className="flex-1 max-w-xs px-3 py-2 border border-gray-300 rounded-lg outline-none focus:ring-2 focus:ring-blue-500"
                    />
                  </div>
                )
              })}
            </div>
          )}

          <div className="flex gap-3 justify-end">
            <button type="button" onClick={() => setShowForm(false)} className="px-4 py-2 text-sm text-gray-600">{t("common.cancel")}</button>
            <button type="submit" className="px-4 py-2 bg-blue-600 text-white rounded-lg text-sm font-medium hover:bg-blue-700 transition">{t("journeys.save")}</button>
          </div>
        </form>
      )}

      <div className="space-y-3">
        {journeys?.map((j) => (
          <div key={j.id} className="bg-white p-5 rounded-xl border border-gray-200 flex items-center justify-between">
            <div className="flex items-center gap-4">
              <Calendar className="h-8 w-8 text-blue-500" />
              <div>
                <p className="font-semibold">{j.departure_date} at {j.departure_time}</p>
                <p className="text-sm text-gray-500">
                  {j.route ? `${j.route.origin} → ${j.route.destination}` : `Route: ${j.route_id.slice(0, 8)}...`}
                  {j.bus && <span> · {j.bus.registration_number}</span>}
                </p>
                {j.vehicle_type === "bateau" && (j.bus?.classes?.length ?? 0) > 0 && (
                  <p className="text-xs text-purple-700 mt-1">{j.bus!.classes!.map((cls) => `${cls.name} ${cls.price} USD`).join(" · ")}</p>
                )}
              </div>
            </div>
            <div className="flex items-center gap-3">
              <span className={`text-xs px-2 py-1 rounded-full ${statusColors[j.status] || "bg-gray-100"}`}>{getStatusLabel(j.status)}</span>
              {j.status === "scheduled" && (
                <button onClick={() => updateStatus(j.id, "boarding")} className="text-xs text-blue-600 hover:underline">{getActionLabel("startBoarding")}</button>
              )}
              {j.status === "boarding" && (
                <button onClick={() => updateStatus(j.id, "departed")} className="text-xs text-purple-600 hover:underline">{getActionLabel("markDeparted")}</button>
              )}
              {j.status === "departed" && (
                <button onClick={() => updateStatus(j.id, "completed")} className="text-xs text-green-600 hover:underline">{getActionLabel("complete")}</button>
              )}
              {(j.status === "scheduled" || j.status === "boarding") && (
                <button onClick={() => updateStatus(j.id, "cancelled")} className="text-xs text-red-500 hover:underline">{getActionLabel("cancel")}</button>
              )}
            </div>
          </div>
        ))}
        {(journeys?.length ?? 0) === 0 && !showForm && (
          <p className="text-gray-500 text-center py-8">{t("common.noJourneys") || "No journeys scheduled yet."}</p>
        )}
      </div>
    </div>
  )
}