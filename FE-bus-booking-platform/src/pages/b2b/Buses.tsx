import { useEffect, useState } from "react"
import { api } from "../../api/client"
import type { Bus, Class } from "../../types"
import { Plus, Trash2, Anchor, Bike, Ship, X } from "lucide-react"
import { useTranslate } from "../../hooks/useTranslate"

type VehicleType = "bus" | "moto" | "bateau"

const VEHICLE_CONFIG: Record<VehicleType, { icon: React.ReactNode; color: string }> = {
  bus: { icon: <Anchor className="h-4 w-4" />, color: "bg-blue-600 hover:bg-blue-700" },
  moto: { icon: <Bike className="h-4 w-4" />, color: "bg-green-600 hover:bg-green-700" },
  bateau: { icon: <Ship className="h-4 w-4" />, color: "bg-purple-600 hover:bg-purple-700" },
}

const CLASS_PRESETS = ["Économique", "Business", "VIP"]

export default function Buses() {
  const { t } = useTranslate()
  const [buses, setBuses] = useState<Bus[]>([])
  const [showForm, setShowForm] = useState(false)
  const [vehicleType, setVehicleType] = useState<VehicleType>("bus")
  const [form, setForm] = useState({
    registration_number: "",
    capacity: 40,
    driver_name: "",
    // bateau classes
    classes: [] as { name: string; price: number; available_seats: number }[],
  })

  useEffect(() => {
    api.get<any>("/buses").then((data) => setBuses(Array.isArray(data) ? data : [])).catch(console.error)
  }, [])

  const resetForm = (type: VehicleType) => {
    setForm({
      registration_number: "",
      capacity: type === "moto" ? 2 : type === "bateau" ? 80 : 40,
      driver_name: "",
      classes: type === "bateau" ? CLASS_PRESETS.map((name) => ({ name, price: 0, available_seats: 0 })) : [],
    })
  }

  // Computed: total seats from all classes
  const totalClassesSeats = form.classes.reduce((sum, cls) => sum + (cls.available_seats || 0), 0)

  const handleVehicleTypeChange = (type: VehicleType) => {
    setVehicleType(type)
    resetForm(type)
    setShowForm(true)
  }

  const addClass = () => {
    if (totalClassesSeats >= form.capacity) return
    setForm((f) => ({ ...f, classes: [...f.classes, { name: "", price: 0, available_seats: 0 }] }))
  }

  const removeClass = (index: number) => {
    setForm((f) => ({ ...f, classes: f.classes.filter((_, i) => i !== index) }))
  }

  const updateClass = (index: number, field: string, value: string | number) => {
    setForm((f) => {
      const newClasses = [...f.classes]
      newClasses[index] = { ...newClasses[index], [field]: value }
      return { ...f, classes: newClasses }
    })
  }

  const getVehicleLabel = (type: VehicleType) => {
    return t(`fleet.vehicleTypes.${type}`) || type
  }

  const getSaveButtonLabel = (type: VehicleType) => {
    const key = `fleet.save${type.charAt(0).toUpperCase() + type.slice(1)}` as keyof typeof t
    return t(key) || t("fleet.saveVehicle")
  }

  const getRegistrationLabel = (type: VehicleType) => {
    if (type === "bateau") return t("fleet.boatName")
    return t("fleet.registrationNumber")
  }

  const getRegistrationPlaceholder = (type: VehicleType) => {
    if (type === "bateau") return "BAT-001"
    if (type === "moto") return "MOTO-001"
    return "1234-A-5678"
  }

  const getDriverLabel = (type: VehicleType) => {
    if (type === "bateau") return t("fleet.captainName")
    if (type === "moto") return t("fleet.driverName")
    return t("fleet.driverOrCaptainName")
  }

  const getDriverPlaceholder = (type: VehicleType) => {
    if (type === "bateau") return "e.g. Captain Nemo"
    if (type === "moto") return "e.g. Rider Name"
    return "e.g. Ahmed El Mansouri"
  }

  // Helper to safely stringify seat configuration
  const stringifySeatConfig = (config: { rows: number; columns: number; layout: string } | null | undefined): string => {
    if (!config) return ""
    return JSON.stringify(config)
  }

  const createBus = async (e: React.FormEvent) => {
    e.preventDefault()

    // Validation: total classes seats must not exceed capacity
    if (vehicleType === "bateau" && totalClassesSeats > form.capacity) {
      alert(t("fleet.capacityExceededError") || `Total classes seats (${totalClassesSeats}) cannot exceed capacity (${form.capacity})`)
      return
    }

    try {
      const seatConfig = { rows: Math.ceil(form.capacity / 5), columns: 5, layout: "2+2+1" }
      const payload: any = {
        registration_number: form.registration_number,
        capacity: form.capacity,
        vehicle_type: vehicleType,
        driver_name: form.driver_name,
        seat_configuration: stringifySeatConfig(seatConfig),
      }

      // For bateau, include classes in the payload
      if (vehicleType === "bateau") {
        payload.classes = form.classes
          .filter((c) => c.name && c.available_seats > 0)
          .map((c) => ({
            name: c.name,
            price: c.price,
            available_seats: c.available_seats,
            seat_configuration: stringifySeatConfig({ rows: Math.ceil(c.available_seats / 5), columns: 5, layout: "2+2+1" }),
          }))
      }

      await api.post("/buses", payload)

      const updated = await api.get<any>("/buses")
      setBuses(Array.isArray(updated) ? updated : [])
      setShowForm(false)
      resetForm(vehicleType)
    } catch (err) {
      alert((err as Error).message)
    }
  }

  const deleteBus = async (id: string) => {
    if (!confirm("Delete this vehicle?")) return
    try {
      await api.delete(`/buses/${id}`)
      setBuses((buses) => buses.filter((b) => b.id !== id))
    } catch (err) {
      alert((err as Error).message)
    }
  }

  const getVehicleIcon = (type: string) => {
    switch (type) {
      case "moto": return <Bike className="h-4 w-4" />
      case "bateau": return <Ship className="h-4 w-4" />
      default: return <Anchor className="h-4 w-4" />
    }
  }

  const getVehicleColor = (type: string) => {
    switch (type) {
      case "moto": return "bg-green-100 text-green-700"
      case "bateau": return "bg-purple-100 text-purple-700"
      default: return "bg-blue-100 text-blue-700"
    }
  }

  return (
    <div>
      <div className="flex items-center justify-between mb-6">
        <h1 className="text-2xl font-bold">{t("nav.fleet")}</h1>
        <div className="flex gap-2">
          {(["bus", "moto", "bateau"] as VehicleType[]).map((type) => (
            <button
              key={type}
              onClick={() => handleVehicleTypeChange(type)}
              className={`flex items-center gap-2 px-4 py-2 rounded-lg text-sm font-medium transition ${VEHICLE_CONFIG[type].color} text-white`}
            >
              <Plus className="h-4 w-4" /> {t("fleet.addVehicle", { type: getVehicleLabel(type) })}
            </button>
          ))}
        </div>
      </div>

      {showForm && (
        <form onSubmit={createBus} className="bg-white p-6 rounded-xl border border-gray-200 mb-6 space-y-4">
          {/* Vehicle type indicator */}
          <div className="flex items-center justify-between">
            <div className="flex items-center gap-2 text-sm text-gray-500">
              <span>{t("common.vehicleType") || "Vehicle Type:"}</span>
              <span className={`px-2 py-1 rounded-full text-xs font-medium ${getVehicleColor(vehicleType)}`}>
                {getVehicleIcon(vehicleType)} {getVehicleLabel(vehicleType)}
              </span>
            </div>
            <button
              type="button"
              onClick={() => setShowForm(false)}
              className="text-gray-400 hover:text-gray-600"
            >
              <X className="h-5 w-5" />
            </button>
          </div>

          <div className="grid md:grid-cols-3 gap-4">
            <div>
              <label htmlFor="vehicle-reg" className="text-sm font-medium text-gray-700">{getRegistrationLabel(vehicleType)}</label>
              <input
                id="vehicle-reg"
                name="registration_number"
                required
                value={form.registration_number}
                onChange={(e) => setForm({ ...form, registration_number: e.target.value })}
                className="mt-1 w-full px-3 py-2 border border-gray-300 rounded-lg focus:ring-2 focus:ring-blue-500 outline-none"
                placeholder={getRegistrationPlaceholder(vehicleType)}
              />
            </div>
            <div>
              <label htmlFor="vehicle-capacity" className="text-sm font-medium text-gray-700">{t("fleet.capacity")}</label>
              <input
                id="vehicle-capacity"
                name="capacity"
                type="number"
                required
                min={1}
                value={form.capacity}
                onChange={(e) => setForm({ ...form, capacity: parseInt(e.target.value) })}
                className="mt-1 w-full px-3 py-2 border border-gray-300 rounded-lg focus:ring-2 focus:ring-blue-500 outline-none"
              />
            </div>
            <div>
              <label htmlFor="vehicle-driver" className="text-sm font-medium text-gray-700">{getDriverLabel(vehicleType)}</label>
              <input
                id="vehicle-driver"
                name="driver_name"
                value={form.driver_name}
                onChange={(e) => setForm({ ...form, driver_name: e.target.value })}
                className="mt-1 w-full px-3 py-2 border border-gray-300 rounded-lg focus:ring-2 focus:ring-blue-500 outline-none"
                placeholder={getDriverPlaceholder(vehicleType)}
              />
            </div>
          </div>

          {/* Bateau Classes Form */}
          {vehicleType === "bateau" && (
            <div className="border-t pt-4 space-y-4">
              {/* Real-time sum indicator */}
              <div className="flex items-center justify-between mb-4 p-3 rounded-lg"
                style={{ backgroundColor: totalClassesSeats > form.capacity ? '#fef2f2' : '#f0fdf4', border: totalClassesSeats > form.capacity ? '1px solid #fca5a5' : '1px solid #86efac' }}>
                <div className="flex items-center gap-2">
                  <span className="text-sm font-medium text-gray-700">{t("fleet.classesTotalSeats") || "Total Classes Seats:"}</span>
                  <span className={`text-xl font-bold ${totalClassesSeats > form.capacity ? 'text-red-600' : 'text-green-600'}`}>
                    {totalClassesSeats} / {form.capacity}
                  </span>
                </div>
                {totalClassesSeats > form.capacity && (
                  <span className="text-sm text-red-600 font-medium">{t("fleet.capacityExceeded") || "Exceeds capacity!"}</span>
                )}
              </div>
              <div className="flex items-center justify-between">
                <h4 className="font-medium text-gray-800">{t("fleet.classesConfiguration")}</h4>
                <button type="button" onClick={addClass} className="text-sm text-purple-600 hover:text-purple-700" disabled={totalClassesSeats >= form.capacity}>
                  {t("fleet.addClass")}
                </button>
              </div>
              <p className="text-xs text-gray-500">{t("fleet.classesHint")}</p>
              <datalist id="class-presets">
                {CLASS_PRESETS.map((name) => <option key={name} value={name} />)}
              </datalist>
              {form.classes.map((cls, index) => (
                <div key={index} className="grid md:grid-cols-3 gap-3 p-3 bg-gray-50 rounded-lg">
                  <div>
                    <label className="text-xs font-medium text-gray-600">{t("fleet.className")}</label>
                    <input
                      type="text"
                      list="class-presets"
                      required
                      value={cls.name}
                      onChange={(e) => updateClass(index, "name", e.target.value)}
                      className="mt-1 w-full px-2 py-1 text-sm border border-gray-300 rounded focus:ring-2 focus:ring-purple-500 outline-none"
                      placeholder={t("fleet.classNamePlaceholder")}
                    />
                  </div>
                  <div>
                    <label className="text-xs font-medium text-gray-600">{t("fleet.availableSeats")}</label>
                    <input
                      type="number"
                      required
                      min={1}
                      max={form.capacity - (totalClassesSeats - cls.available_seats)}
                      value={cls.available_seats || ""}
                      onChange={(e) => updateClass(index, "available_seats", parseInt(e.target.value) || 0)}
                      className="mt-1 w-full px-2 py-1 text-sm border border-gray-300 rounded focus:ring-2 focus:ring-purple-500 outline-none"
                    />
                  </div>
                  <div className="flex items-end">
                    {form.classes.length > 1 && (
                      <button
                        type="button"
                        onClick={() => removeClass(index)}
                        className="text-red-500 hover:text-red-700 text-sm"
                      >
                        {t("fleet.remove")}
                      </button>
                    )}
                  </div>
                </div>
              ))}
            </div>
          )}

          <div className="flex gap-3 justify-end">
            <button type="button" onClick={() => setShowForm(false)} className="px-4 py-2 text-sm text-gray-600 hover:text-gray-800">
              {t("common.cancel")}
            </button>
            <button type="submit" className="px-4 py-2 bg-blue-600 text-white rounded-lg text-sm font-medium hover:bg-blue-700 transition">
              {getSaveButtonLabel(vehicleType)}
            </button>
          </div>
        </form>
      )}

      <div className="grid md:grid-cols-2 lg:grid-cols-3 gap-4">
        {buses?.map((bus) => (
          <div key={bus.id} className="bg-white p-5 rounded-xl border border-gray-200 hover:shadow-sm transition">
            <div className="flex items-start justify-between">
              <div>
                <div className="flex items-center gap-2">
                  <h3 className="font-semibold text-lg">{bus.registration_number}</h3>
                  <span className={`inline-flex items-center px-2 py-1 text-xs font-medium rounded-full ${getVehicleColor(bus.vehicle_type || "bus")}`}>
                    {getVehicleIcon(bus.vehicle_type || "bus")} {getVehicleLabel(bus.vehicle_type as VehicleType)}
                  </span>
                </div>
                <p className="text-sm text-gray-500">{bus.capacity} {t("common.seats") || "seats"}</p>
                {bus.driver_name && (
                  <p className="text-xs text-amber-600 mt-1 flex items-center gap-1">
                    <span>{bus.vehicle_type === "bateau" ? "⚓" : bus.vehicle_type === "moto" ? "🏍️" : "🚌"}</span> {bus.vehicle_type === "bateau" ? t("fleet.captainName") : t("fleet.driverName")}: {bus.driver_name}
                  </p>
                )}
                {/* Display classes for bateau */}
                {bus.vehicle_type === "bateau" && bus.classes && bus.classes.length > 0 && (
                  <div className="mt-3 space-y-1">
                    <p className="text-xs font-medium text-gray-600">{t("fleet.classesConfiguration")}:</p>
                    {bus.classes.map((cls: Class) => (
                      <div key={cls.id} className="text-xs text-gray-700 bg-purple-50 px-2 py-1 rounded flex justify-between">
                        <span>{cls.name}</span>
                        <span className="font-medium">{cls.price > 0 && `${cls.price} USD • `}{cls.available_seats} {t("common.seats") || "seats"}</span>
                      </div>
                    ))}
                  </div>
                )}
              </div>
              <button onClick={() => deleteBus(bus.id)} className="p-1 text-gray-400 hover:text-red-500">
                <Trash2 className="h-4 w-4" />
              </button>
            </div>
            <span className={`inline-block mt-3 text-xs px-2 py-1 rounded-full ${bus.is_active ? "bg-green-100 text-green-700" : "bg-red-100 text-red-700"}`}>
              {bus.is_active ? t("common.active") : t("common.inactive")}
            </span>
          </div>
        ))}
        {(buses?.length ?? 0) === 0 && !showForm && (
          <p className="text-gray-500 col-span-full text-center py-8">{t("common.noVehicles") || "No vehicles yet. Add your first bus, moto, or bateau!"}</p>
        )}
      </div>
    </div>
  )
}