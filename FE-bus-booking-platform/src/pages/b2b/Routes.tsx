import { useEffect, useState } from "react"
import { api } from "../../api/client"
import type { Route } from "../../types"
import ClassPriceInputs from "../../components/ClassPriceInputs"
import { classKey, fleetClassNames, routeClassPrice } from "../../lib/classPrices"
import { Plus, Trash2, MapPin, Ship, Bike, Bus, X, ChevronDown, ChevronUp, Pencil } from "lucide-react"
import { useTranslate } from "../../hooks/useTranslate"

export default function Routes() {
  const { t } = useTranslate()
  const [routes, setRoutes] = useState<Route[]>([])
  const [showForm, setShowForm] = useState(false)
  const [formType, setFormType] = useState<"bus" | "moto" | "bateau" | null>(null)
  const [expandedRoute, setExpandedRoute] = useState<string | null>(null)
  const [classNames, setClassNames] = useState<string[]>([])
  // Route whose class prices are being edited
  const [editing, setEditing] = useState<{ id: string; prices: Record<string, string> } | null>(null)

  const [form, setForm] = useState({
    name: "",
    origin: "",
    destination: "",
    base_price: 50,
    vehicle_type: "bus" as "bus" | "moto" | "bateau",
    stops: [{ location: "", stop_order: 0, stop_price: 0 }],
    class_prices: {} as Record<string, string>,
  })

  useEffect(() => {
    api.get<any>("/routes").then((data) => setRoutes(Array.isArray(data) ? data : [])).catch(console.error)
    // Classes of the boats, to price each one on a boat route
    api.get<any>("/buses").then((data) => setClassNames(fleetClassNames(Array.isArray(data) ? data : []))).catch(console.error)
  }, [])

  const toClassPrices = (prices: Record<string, string>) =>
    Object.entries(prices)
      .filter(([, price]) => parseFloat(price) > 0)
      .map(([class_name, price]) => ({ class_name, price: parseFloat(price) }))

  const openForm = (type: "bus" | "moto" | "bateau") => {
    setFormType(type)
    setShowForm(true)
    setForm({
      name: "",
      origin: "",
      destination: "",
      base_price: 50,
      vehicle_type: type,
      stops: [{ location: "", stop_order: 0, stop_price: 0 }],
      class_prices: {},
    })
  }

  const createRoute = async (e: React.FormEvent) => {
    e.preventDefault()
    const classPrices = form.vehicle_type === "bateau" ? toClassPrices(form.class_prices) : []
    if (form.vehicle_type === "bateau" && classPrices.length === 0) {
      alert(t(classNames.length > 0 ? "routes.classPriceRequired" : "routes.createBateauClassesFirst"))
      return
    }
    try {
      const payload = {
        name: form.name,
        origin: form.origin,
        destination: form.destination,
        // A boat has no single price: the API uses its cheapest class
        base_price: form.vehicle_type === "bateau" ? 0 : form.base_price,
        vehicle_type: form.vehicle_type,
        stops: form.stops.filter((s) => s.location.trim()).map((s, i) => ({
          location: s.location,
          stop_order: i,
          arrival_offset_minutes: 0,
          departure_offset_minutes: 0,
          stop_price: s.stop_price,
        })),
        class_prices: classPrices,
      }
      await api.post("/routes", payload)
      const updated = await api.get<any>("/routes")
      setRoutes(Array.isArray(updated) ? updated : [])
      setShowForm(false)
      setFormType(null)
    } catch (err) {
      alert((err as Error).message)
    }
  }

  const startEditing = (route: Route) => {
    const names = editableNames(route)
    setEditing({ id: route.id, prices: Object.fromEntries(names.map((n) => [n, String(routeClassPrice(route, n) || "")])) })
  }

  // Classes of the fleet, plus those the route already prices
  const editableNames = (route: Route) => {
    const known = new Set(classNames.map(classKey))
    return [...classNames, ...(route.class_prices ?? []).map((cp) => cp.class_name).filter((n) => !known.has(classKey(n)))]
  }

  const saveClassPrices = async () => {
    if (!editing) return
    const classPrices = toClassPrices(editing.prices)
    if (classPrices.length === 0) {
      alert(t("routes.classPriceRequired"))
      return
    }
    try {
      const updated = await api.put<Route>(`/routes/${editing.id}/class-prices`, { class_prices: classPrices })
      setRoutes(routes.map((r) => (r.id === updated.id ? { ...r, base_price: updated.base_price, class_prices: updated.class_prices } : r)))
      setEditing(null)
    } catch (err) {
      alert((err as Error).message)
    }
  }

  const deleteRoute = async (id: string) => {
    if (!confirm(t("routes.cancel") + "?")) return
    try {
      await api.delete(`/routes/${id}`)
      setRoutes((routes ?? []).filter((r) => r.id !== id))
    } catch (err) {
      alert((err as Error).message)
    }
  }

  const toggleExpand = (id: string) => {
    setExpandedRoute(expandedRoute === id ? null : id)
  }

  const getVehicleIcon = (type: string) => {
    switch (type) {
      case "bus": return <Bus className="h-4 w-4" />
      case "moto": return <Bike className="h-4 w-4" />
      case "bateau": return <Ship className="h-4 w-4" />
      default: return <Bus className="h-4 w-4" />
    }
  }

  const getVehicleTypeLabel = (type: string) => {
    switch (type) {
      case "bus": return t("routes.routeTypeBus")
      case "moto": return t("routes.routeTypeMoto")
      case "bateau": return t("routes.routeTypeBateau")
      default: return type
    }
  }

  return (
    <div>
      <div className="flex items-center justify-between mb-6">
        <h1 className="text-2xl font-bold">{t("routes.title")}</h1>
        <div className="flex gap-2">
          <button
            onClick={() => openForm("bus")}
            className="flex items-center gap-2 bg-blue-600 text-white px-4 py-2 rounded-lg text-sm font-medium hover:bg-blue-700 transition"
          >
            <Bus className="h-4 w-4" /> {t("routes.addRouteBus")}
          </button>
          <button
            onClick={() => openForm("moto")}
            className="flex items-center gap-2 bg-green-600 text-white px-4 py-2 rounded-lg text-sm font-medium hover:bg-green-700 transition"
          >
            <Bike className="h-4 w-4" /> {t("routes.addRouteMoto")}
          </button>
          <button
            onClick={() => openForm("bateau")}
            className="flex items-center gap-2 bg-purple-600 text-white px-4 py-2 rounded-lg text-sm font-medium hover:bg-purple-700 transition"
          >
            <Ship className="h-4 w-4" /> {t("routes.addRouteBateau")}
          </button>
        </div>
      </div>

      {showForm && formType && (
        <form onSubmit={createRoute} className="bg-white p-6 rounded-xl border border-gray-200 mb-6 space-y-4">
          <div className="flex items-center justify-between mb-4">
            <h2 className="text-xl font-semibold">{t("routes.title")} - {getVehicleTypeLabel(formType)}</h2>
            <button type="button" onClick={() => { setShowForm(false); setFormType(null); }} className="p-1 text-gray-400 hover:text-red-500">
              <X className="h-5 w-5" />
            </button>
          </div>

          <div className="grid md:grid-cols-2 gap-4">
            <div>
              <label htmlFor="route-name" className="text-sm font-medium text-gray-700">{t("routes.routeName")}</label>
              <input id="route-name" name="name" required value={form.name} onChange={(e) => setForm({ ...form, name: e.target.value })}
                className="mt-1 w-full px-3 py-2 border border-gray-300 rounded-lg outline-none focus:ring-2 focus:ring-blue-500" placeholder={t("routes.routeNamePlaceholder")} />
            </div>
            {form.vehicle_type !== "bateau" && <div>
              <label htmlFor="route-price" className="text-sm font-medium text-gray-700">{t("routes.basePrice")}</label>
              <input id="route-price" name="base_price" type="number" required min={0} step={0.01} value={form.base_price} onChange={(e) => setForm({ ...form, base_price: parseFloat(e.target.value) || 0 })}
                className="mt-1 w-full px-3 py-2 border border-gray-300 rounded-lg outline-none focus:ring-2 focus:ring-blue-500" />
            </div>}
            <div>
              <label htmlFor="route-origin" className="text-sm font-medium text-gray-700">{t("routes.origin")}</label>
              <input id="route-origin" name="origin" required value={form.origin} onChange={(e) => setForm({ ...form, origin: e.target.value })}
                className="mt-1 w-full px-3 py-2 border border-gray-300 rounded-lg outline-none focus:ring-2 focus:ring-blue-500" placeholder="Kinshasa" />
            </div>
            <div>
              <label htmlFor="route-destination" className="text-sm font-medium text-gray-700">{t("routes.destination")}</label>
              <input id="route-destination" name="destination" required value={form.destination} onChange={(e) => setForm({ ...form, destination: e.target.value })}
                className="mt-1 w-full px-3 py-2 border border-gray-300 rounded-lg outline-none focus:ring-2 focus:ring-blue-500" placeholder="Lubumbashi" />
            </div>
          </div>

          {/* Vehicle Type Selection (read-only in form, shown for info) */}
          <div>
            <label className="text-sm font-medium text-gray-700">{t("routes.vehicleType")}</label>
            <div className="mt-1 flex items-center gap-3 p-3 bg-gray-50 rounded-lg">
              {getVehicleIcon(form.vehicle_type)}
              <span className="font-medium">{getVehicleTypeLabel(form.vehicle_type)}</span>
            </div>
          </div>

          {/* Class Prices for Bateau */}
          {form.vehicle_type === "bateau" && (
            <div className="space-y-3">
              <div>
                <p className="text-sm font-medium text-gray-700">{t("routes.classPrices")}</p>
                <p className="text-xs text-gray-500">{t("routes.classPricesHelp")}</p>
              </div>
              {classNames.length > 0 ? (
                <ClassPriceInputs names={classNames} prices={form.class_prices} onChange={(class_prices) => setForm({ ...form, class_prices })} />
              ) : (
                <p className="text-amber-700 bg-amber-50 border border-amber-200 rounded-lg p-3 text-sm">{t("routes.createBateauClassesFirst")}</p>
              )}
            </div>
          )}

          {/* Stops */}
          <div>
            <label className="text-sm font-medium text-gray-700">{t("routes.stops")}</label>
            {form.stops.map((stop, i) => (
              <div key={i} className="flex items-center gap-2 mt-2">
                <MapPin className="h-4 w-4 text-gray-400" />
                <input id={"stop-location-" + i} name={"stop_location_" + i} value={stop.location} onChange={(e) => {
                  const stops = [...form.stops]; stops[i].location = e.target.value; setForm({ ...form, stops })
                }} className="flex-1 px-3 py-2 border border-gray-300 rounded-lg outline-none focus:ring-2 focus:ring-blue-500" placeholder={t("routes.stopLocation")} />
                <button type="button" onClick={() => setForm({ ...form, stops: form.stops.filter((_, j) => j !== i) })}
                  className="p-1 text-red-400 hover:text-red-600"><Trash2 className="h-4 w-4" /></button>
              </div>
            ))}
            <button type="button" onClick={() => setForm({ ...form, stops: [...form.stops, { location: "", stop_order: form.stops.length, stop_price: 0 }] })}
              className="mt-2 text-sm text-blue-600 hover:text-blue-800 flex items-center gap-1">
              <Plus className="h-4 w-4" /> {t("routes.addStop")}
            </button>
          </div>

          <div className="flex gap-3 justify-end">
            <button type="button" onClick={() => { setShowForm(false); setFormType(null); }} className="px-4 py-2 text-sm text-gray-600">{t("routes.cancel")}</button>
            <button type="submit" className="px-4 py-2 bg-blue-600 text-white rounded-lg text-sm font-medium hover:bg-blue-700 transition">
              {formType === "bus" && t("routes.saveBusRoute")}
              {formType === "moto" && t("routes.saveMotoRoute")}
              {formType === "bateau" && t("routes.saveBateauRoute")}
            </button>
          </div>
        </form>
      )}

      <div className="space-y-4">
        {routes?.map((route) => {
          const isExpanded = expandedRoute === route.id
          return (
            <div key={route.id} className="bg-white rounded-xl border border-gray-200 overflow-hidden">
              <button
                onClick={() => toggleExpand(route.id)}
                className="w-full p-5 flex items-start justify-between text-left"
              >
                <div className="flex items-center gap-3">
                  <div className="p-2 bg-gray-100 rounded-lg">
                    {getVehicleIcon(route.vehicle_type || "bus")}
                  </div>
                  <div>
                    <h3 className="font-semibold text-lg">{route.name}</h3>
                    <p className="text-sm text-gray-500">{route.origin} → {route.destination}</p>
                    <div className="flex items-center gap-3 mt-1">
                      <span className="text-sm font-medium text-blue-600">{route.vehicle_type === "bateau" && `${t("search.from")} `}{route.base_price} {t("common.mad")}</span>
                      <span className="px-2 py-0.5 text-xs bg-gray-100 text-gray-600 rounded">{getVehicleTypeLabel(route.vehicle_type || "bus")}</span>
                      {route.stops?.length > 0 && (
                        <span className="flex items-center gap-1 text-xs text-gray-500">
                          <MapPin className="h-3 w-3" /> {route.stops?.length ?? 0} {t("common.seats").replace("seats", "stops")}
                        </span>
                      )}
                    </div>
                  </div>
                </div>
                <div className="flex items-center gap-2">
                  {route.vehicle_type === "bateau" && route.class_prices && route.class_prices.length > 0 && (
                    <span className="text-xs text-gray-500">{route.class_prices.length} classes</span>
                  )}
                  <button onClick={(e) => { e.stopPropagation(); deleteRoute(route.id) }} className="p-1 text-gray-400 hover:text-red-500"><Trash2 className="h-4 w-4" /></button>
                  <span className="text-gray-400">
                    {isExpanded ? <ChevronUp className="h-5 w-5" /> : <ChevronDown className="h-5 w-5" />}
                  </span>
                </div>
              </button>

              {isExpanded && (
                <div className="border-t border-gray-200 p-5 bg-gray-50">
                  {/* Stops */}
                  {route.stops?.length > 0 && (
                    <div className="mb-4">
                      <h4 className="font-medium text-sm text-gray-700 mb-2">{t("routes.stops")}</h4>
                      <div className="space-y-1">
                        {route.stops.map((stop, i) => (
                          <div key={i} className="flex items-center gap-2 text-sm text-gray-600">
                            <span className="w-6 text-center">{i + 1}.</span>
                            <MapPin className="h-3 w-3" />
                            <span>{stop.location}</span>
                            {stop.stop_price > 0 && (
                              <span className="ml-auto font-medium text-blue-600">{stop.stop_price} USD</span>
                            )}
                          </div>
                        ))}
                      </div>
                    </div>
                  )}

                  {/* Class Prices for Bateau */}
                  {route.vehicle_type === "bateau" && (
                    <div>
                      <div className="flex items-center justify-between mb-2">
                        <h4 className="font-medium text-sm text-gray-700">{t("routes.classPricesList")}</h4>
                        {editing?.id !== route.id && (
                          <button type="button" onClick={() => startEditing(route)} className="text-sm text-purple-600 hover:text-purple-800 flex items-center gap-1">
                            <Pencil className="h-3 w-3" /> {t("routes.editPrices")}
                          </button>
                        )}
                      </div>
                      {editing?.id === route.id ? (
                        <div className="space-y-3">
                          <ClassPriceInputs names={editableNames(route)} prices={editing.prices} onChange={(prices) => setEditing({ id: route.id, prices })} />
                          <p className="text-xs text-gray-500">{t("routes.editPricesHint")}</p>
                          <div className="flex gap-3 justify-end">
                            <button type="button" onClick={() => setEditing(null)} className="px-4 py-2 text-sm text-gray-600">{t("common.cancel")}</button>
                            <button type="button" onClick={saveClassPrices} className="px-4 py-2 bg-purple-600 text-white rounded-lg text-sm font-medium hover:bg-purple-700 transition">{t("routes.savePrices")}</button>
                          </div>
                        </div>
                      ) : (
                        <div className="grid grid-cols-1 sm:grid-cols-2 lg:grid-cols-3 gap-2">
                          {route.class_prices?.map((cp) => (
                            <div key={cp.id} className="bg-white p-3 rounded-lg border border-gray-200">
                              <p className="text-sm font-medium">{cp.class_name}</p>
                              <p className="text-lg font-bold text-purple-600">{cp.price} {t("common.mad")}</p>
                            </div>
                          ))}
                        </div>
                      )}
                    </div>
                  )}
                </div>
              )}
            </div>
          )
        })}
        {(routes?.length ?? 0) === 0 && !showForm && (
          <p className="text-gray-500 text-center py-8">{t("routes.noRoutes")}</p>
        )}
      </div>
    </div>
  )
}