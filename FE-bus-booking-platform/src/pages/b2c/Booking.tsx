import { useState, useEffect, useRef, useCallback } from "react"
import { useNavigate } from "react-router-dom"
import { useSelector } from "react-redux"
import { api } from "../../api/client"
import { useAuth } from "../../hooks/useAuth"
import { useTranslate } from "../../hooks/useTranslate"
import type { RootState } from "../../store"
import type { Booking, Ticket, Class } from "../../types"
import { ArrowLeft, Bus, User, Mail, CreditCard, CheckCircle, Download, ExternalLink, XCircle, MapPin, Clock, Compass, Printer, Radio, Anchor } from "lucide-react"
import { QRCodeCanvas } from "qrcode.react"
import { downloadTicketPdf } from "../../lib/ticketPdf"

// Parse layout to get left and right column counts (e.g. "2+2" => [2, 2], "3+2" => [3, 2])
const parseLayout = (layout: string): { leftCols: number; rightCols: number } => {
  const parts = layout.split("+").map(Number)
  return { leftCols: parts[0] || 2, rightCols: parts[1] || 2 }
}

export default function Booking() {
  const { t } = useTranslate()
  const journey = useSelector((state: RootState) => state.booking.selectedJourney)
  const { isAuthenticated } = useAuth()
  const navigate = useNavigate()

  const [passengers, setPassengers] = useState([{ name: "", phone: "", seat: "", class_id: "" }])
  const [guestEmail, setGuestEmail] = useState("")
  const [guestName, setGuestName] = useState("")
  const [loading, setLoading] = useState(false)
  const [confirmedBooking, setConfirmedBooking] = useState<Booking | null>(null)
  const [downloadingId, setDownloadingId] = useState<string | null>(null)
  const [bookedSeats, setBookedSeats] = useState<string[]>([])
  const [seatsLoading, setSeatsLoading] = useState(true)
  const [seatsUpdated, setSeatsUpdated] = useState(false)
  const [selectedClass, setSelectedClass] = useState<Class | null>(null)
  const updateTimeoutRef = useRef<ReturnType<typeof setTimeout> | null>(null)

  const fetchBookedSeats = useCallback(async () => {
    if (!journey || confirmedBooking) return
    try {
      const data = await api.get<{ booked_seats: string[] }>(`/journeys/${journey.id}/seats`)
      const incoming = data.booked_seats || []
      setBookedSeats((prev) => {
        if (JSON.stringify(prev) !== JSON.stringify(incoming)) {
          setSeatsUpdated(true)
        }
        return incoming
      })
    } catch {
      // Silent fail on polling errors
    } finally {
      setSeatsLoading(false)
    }
  }, [journey, confirmedBooking])

  // Initial fetch
  useEffect(() => {
    if (!journey) return
    setSeatsLoading(true) // eslint-disable-line react-hooks/set-state-in-effect
    fetchBookedSeats()
  }, [journey, fetchBookedSeats])

  // Auto-clear the update indicator after 2 seconds
  useEffect(() => {
    if (!seatsUpdated) return
    if (updateTimeoutRef.current) clearTimeout(updateTimeoutRef.current)
    updateTimeoutRef.current = setTimeout(() => setSeatsUpdated(false), 2000)
    return () => {
      if (updateTimeoutRef.current) clearTimeout(updateTimeoutRef.current)
    }
  }, [seatsUpdated])

  // Poll every 15 seconds for real-time updates
  useEffect(() => {
    if (!journey || confirmedBooking) return
    const interval = setInterval(fetchBookedSeats, 15000)
    return () => clearInterval(interval)
  }, [journey, confirmedBooking, fetchBookedSeats])

  if (!journey) {
    return (
      <div className="text-center py-20">
        <Compass className="h-12 w-12 text-gray-300 mx-auto mb-4" />
        <p className="text-gray-500">{t("booking.noJourney")}</p>
        <button onClick={() => navigate("/search")} className="mt-4 text-travel-500 hover:text-travel-600 font-medium transition-colors">
          {t("booking.searchTrips")}
        </button>
      </div>
    )
  }

  const seatConfig = journey.bus?.seat_configuration
  const seatRows = seatConfig?.rows ?? 10
  const seatCols = seatConfig?.columns ?? 4
  const seatLayout = seatConfig?.layout ?? "2+2"

  const { leftCols, rightCols } = parseLayout(seatLayout)

  // Check if this is a bateau journey with classes
  const isBateau = journey.vehicle_type === "bateau"
  const classes = journey.bus?.classes || []
  const hasClasses = isBateau && classes.length > 0

  // A boat passenger chooses a class first
  const showClassSelection = hasClasses && !selectedClass

  // Each class of a boat has its own seats: VIP-1, VIP-2...
  const classSeats = (cls: Class) => Array.from({ length: cls.total_seats ?? 0 }, (_, i) => `${cls.seat_prefix}-${i + 1}`)
  const freeSeats = (cls: Class) => (cls.free_seats ?? []).filter((seat) => !bookedSeats.includes(seat))

  const seatGrid: { left: string[]; right: string[] }[] = selectedClass
    ? Array.from({ length: Math.ceil((selectedClass.total_seats ?? 0) / 4) }, (_, row) => {
        const seats = classSeats(selectedClass).slice(row * 4, row * 4 + 4)
        return { left: seats.slice(0, 2), right: seats.slice(2) }
      })
    : Array.from({ length: seatRows }, (_, row) => {
        const seat = (col: number) => `${row + 1}${String.fromCharCode(65 + col)}`
        return {
          left: Array.from({ length: leftCols }, (_, col) => seat(col)),
          right: Array.from({ length: rightCols }, (_, col) => seat(leftCols + col)),
        }
      })
  const isSeatTaken = (seat: string) => (selectedClass ? !freeSeats(selectedClass).includes(seat) : bookedSeats.includes(seat))
  const seatTotal = selectedClass?.total_seats ?? seatRows * seatCols
  const seatsFree = selectedClass ? Math.min(selectedClass.available_seats, freeSeats(selectedClass).length) : seatTotal - bookedSeats.length

  const classIsFull = !!selectedClass && passengers.length >= selectedClass.available_seats
  const addPassenger = () => !classIsFull && setPassengers([...passengers, {
    name: "",
    phone: "",
    seat: selectedClass ? freeSeats(selectedClass).find((seat) => !passengers.some((p) => p.seat === seat)) ?? "" : "",
    class_id: selectedClass?.id ?? "",
  }])
  const removePassenger = (i: number) => setPassengers(passengers.filter((_, j) => j !== i))
  const updatePassenger = (i: number, field: string, value: string) => {
    const updated = [...passengers]
    updated[i] = { ...updated[i], [field]: value }
    setPassengers(updated)
  }

  const handleClassSelect = (cls: Class) => {
    setSelectedClass(cls)
    // Give the first free seats of the class; passengers can change them on the map
    const seats = freeSeats(cls)
    setPassengers(passengers.map((p, i) => ({ ...p, class_id: cls.id, seat: seats[i] ?? "" })))
  }

  const handleClassBack = () => {
    setSelectedClass(null)
    setPassengers(passengers.map((p) => ({ ...p, class_id: "", seat: "" })))
  }

  const handleSubmit = async (e: React.FormEvent) => {
    e.preventDefault()
    if (isBateau && !selectedClass) {
      alert(t(hasClasses ? "booking.chooseClass" : "booking.noClassOnSale"))
      return
    }
    if (selectedClass && passengers.length > selectedClass.available_seats) {
      alert(t("booking.notEnoughSeats", { count: selectedClass.available_seats, class: selectedClass.name }))
      return
    }
    const unseated = passengers.findIndex((p) => !p.seat || (selectedClass && isSeatTaken(p.seat)))
    if (unseated >= 0) {
      alert(t("booking.chooseSeat", { number: unseated + 1 }))
      return
    }
    setLoading(true)
    try {
      const seats = passengers.map((p) => ({
        seat_number: p.seat,
        passenger_name: p.name,
        passenger_phone: p.phone,
        class_id: p.class_id || selectedClass?.id,
      }))

      let booking: Booking
      const payload: any = {
        journey_id: journey.id,
        seats,
      }
      if (selectedClass) {
        payload.class_id = selectedClass.id
      }

      if (!isAuthenticated) {
        payload.guest_email = guestEmail
        payload.guest_name = guestName
        const result = await api.post<{ booking: Booking; email_status: string }>("/guest/checkout", payload)
        booking = result.booking
      } else {
        booking = await api.post<Booking>("/booking", payload)
      }
      setConfirmedBooking(booking)
    } catch (err) {
      alert((err as Error).message)
    } finally {
      setLoading(false)
    }
  }

  const buildTicketData = (ticket: Ticket) => {
    const qrWrapper = document.querySelector(`[data-qr-for="${ticket.id}"]`)
    const qrCanvas = qrWrapper?.querySelector<HTMLCanvasElement>("canvas")
    const qrDataUrl = qrCanvas?.toDataURL("image/png")
    return {
      ticket,
      booking: confirmedBooking!,
      qrDataUrl,
      journey: journey
        ? {
            origin: journey.route?.origin || journey.route?.name?.split(" → ")[0] || "",
            destination: journey.route?.destination || journey.route?.name?.split(" → ")[1] || "",
            date: journey.departure_date,
            departure: journey.departure_time?.slice(0, 5),
            arrival: journey.arrival_time?.slice(0, 5),
          }
        : undefined,
      agencyName: journey?.organization?.name,
      agencyPhone: journey?.organization?.phone,
      busRegistration: journey?.bus?.registration_number,
    }
  }

  const handleDownloadTicket = async (ticket: Ticket) => {
    if (!confirmedBooking) return
    setDownloadingId(ticket.id)
    try {
      await downloadTicketPdf(buildTicketData(ticket))
    } catch (err) {
      alert("Failed to download ticket: " + (err as Error).message)
    } finally {
      setDownloadingId(null)
    }
  }

  const handlePrintTicket = async (ticket: Ticket) => {
    if (!confirmedBooking) return
    setDownloadingId(ticket.id)
    try {
      await downloadTicketPdf(buildTicketData(ticket), "print")
    } catch (err) {
      alert("Failed to print ticket: " + (err as Error).message)
    } finally {
      setDownloadingId(null)
    }
  }

  const selectedSeats = passengers.map((p) => p.seat).filter(Boolean)

  // Confirmation screen after successful booking
  if (confirmedBooking) {
    return (
      <div className="max-w-2xl mx-auto animate-fade-in-up">
        {/* Success Banner */}
        <div className="bg-gradient-to-br from-emerald-500 via-emerald-600 to-green-700 text-white p-8 rounded-2xl text-center mb-8 shadow-xl shadow-emerald-200/50">
          <div className="w-16 h-16 bg-white/20 backdrop-blur-sm rounded-full flex items-center justify-center mx-auto mb-4">
            <CheckCircle className="h-10 w-10" />
          </div>
          <h2 className="text-2xl font-bold mb-1">{t("booking.confirmed")}</h2>
          <p className="text-emerald-100 text-sm max-w-md mx-auto">{t("booking.confirmedDesc")}</p>
          <div className="mt-5 inline-flex items-center gap-2 bg-white/15 backdrop-blur-sm px-5 py-2.5 rounded-xl border border-white/10">
            <span className="text-sm opacity-80">{t("booking.reference")}:</span>
            <span className="text-lg font-bold tracking-wider">{confirmedBooking.booking_reference}</span>
          </div>
        </div>

        {confirmedBooking.status === "pending" && (
          <div role="status" className="mb-6 p-4 bg-amber-50 border border-amber-300 text-amber-900 rounded-xl">
            <p className="font-bold">{t("booking.toPay", { amount: confirmedBooking.total_amount })}</p>
            <p className="text-sm">{t("booking.toPayDesc")}</p>
          </div>
        )}

        {/* Tickets */}
        {confirmedBooking.tickets?.map((ticket) => (
          <div key={ticket.id} className="bg-white rounded-xl border border-gray-100 overflow-hidden mb-4 shadow-md hover:shadow-lg transition-shadow">
            <div className="bg-gradient-to-r from-travel-500 to-rose-500 px-5 py-3 flex items-center justify-between text-white">
              <div className="flex items-center gap-2">
                <Bus className="h-4 w-4" />
                <span className="font-semibold text-sm">{journey.route?.name || t("booking.trip")}</span>
              </div>
              <span className="text-xs bg-white/20 px-2.5 py-1 rounded-full font-medium">
                {t("booking.seat")} {ticket.seat_number}
              </span>
            </div>

            <div className="p-5">
              <div className="grid grid-cols-3 gap-4 mb-4 text-sm">
                <div>
                  <p className="text-gray-400 text-xs uppercase tracking-wide">{t("search.date")}</p>
                  <p className="font-medium">{journey.departure_date}</p>
                </div>
                <div>
                  <p className="text-gray-400 text-xs uppercase tracking-wide">{t("booking.time")}</p>
                  <p className="font-medium flex items-center gap-1"><Clock className="h-3 w-3 text-travel-400" /> {journey.departure_time?.slice(0, 5)} → {journey.arrival_time?.slice(0, 5)}</p>
                </div>
                <div>
                  <p className="text-gray-400 text-xs uppercase tracking-wide">{t("booking.passengerName")}</p>
                  <p className="font-medium">{ticket.passenger_name}</p>
                </div>
              </div>

              {/* QR Code */}
              <div className="flex flex-col items-center py-4 border-t border-dashed border-gray-200">
                <p className="text-xs font-medium text-travel-600 mb-2">{t("myBookings.qrTicket")}</p>
                                <div className="bg-white p-3 rounded-xl shadow-md border border-gray-100" data-qr-for={ticket.id}>
                  <QRCodeCanvas value={ticket.qr_token} size={200} level="M" includeMargin />
                </div>
                <p className="text-xs text-gray-400 mt-2">{t("myBookings.showToBoard")}</p>
              </div>

              {/* Actions */}
                           <div className="flex items-center gap-3 pt-4 border-t border-gray-100">
                <button
                  onClick={() => handleDownloadTicket(ticket)}
                  disabled={downloadingId === ticket.id}
                  className="flex-1 flex items-center justify-center gap-2 bg-gradient-to-r from-emerald-500 to-green-600 text-white py-2.5 rounded-xl text-sm font-medium
                    hover:from-emerald-600 hover:to-green-700 transition-all duration-200 disabled:opacity-50 shadow-sm shadow-emerald-200/50 active:scale-[0.98]"
                >
                  <Download className="h-4 w-4" />
                  {downloadingId === ticket.id ? t("common.loading") : t("myBookings.download")}
                </button>
                <button
                  onClick={() => handlePrintTicket(ticket)}
                  disabled={downloadingId === ticket.id}
                  className="flex-1 flex items-center justify-center gap-2 bg-white border border-gray-200 text-gray-700 py-2.5 rounded-xl text-sm font-medium
                    hover:bg-gray-50 transition-all duration-200 disabled:opacity-50 active:scale-[0.98]"
                >
                  <Printer className="h-4 w-4" />
                  Imprimer
                </button>
              </div>
            </div>
          </div>
        ))}

        {/* Navigation */}
        <div className="flex items-center gap-4 justify-center mt-6">
          {isAuthenticated && (
            <button
              onClick={() => navigate("/my-bookings")}
              className="flex items-center gap-2 text-travel-500 hover:text-travel-600 text-sm font-medium transition-colors"
            >
              <ExternalLink className="h-4 w-4" /> {t("booking.viewBookings")}
            </button>
          )}
          <button
            onClick={() => navigate("/search")}
            className="btn-ghost"
          >
            <ArrowLeft className="h-4 w-4" /> {t("booking.bookAnother")}
          </button>
        </div>
      </div>
    )
  }

  return (
    <div className="grid md:grid-cols-3 gap-8 animate-fade-in">
      {/* Seat Map */}
      <div className="md:col-span-2">
        <button onClick={() => navigate("/search")} className="btn-ghost mb-4">
          <ArrowLeft className="h-4 w-4" /> {t("booking.backToSearch")}
        </button>

        {/* Class Selection for Bateau */}
        {showClassSelection && hasClasses && (
          <div className="bg-white p-6 rounded-xl border border-gray-100 shadow-sm mb-6 animate-fade-in-up">
            <div className="flex items-center gap-3 mb-4">
              <div className="w-9 h-9 bg-gradient-to-br from-blue-50 to-cyan-50 rounded-lg flex items-center justify-center">
                <Anchor className="h-5 w-5 text-blue-500" />
              </div>
              <div>
                <h2 className="font-semibold">{t("booking.selectClass") || "Select Class"}</h2>
                <p className="text-sm text-gray-500">{t("booking.selectClassDesc")}</p>
              </div>
            </div>
            <div className="grid gap-3 md:grid-cols-2 lg:grid-cols-3">
              {classes.map((cls) => (
                <button
                  key={cls.id}
                  type="button"
                  onClick={() => handleClassSelect(cls)}
                  disabled={cls.available_seats <= 0}
                  className="disabled:opacity-50 disabled:cursor-not-allowed p-4 border-2 rounded-xl border-gray-200 hover:border-travel-300 hover:bg-blue-50/50 transition-all duration-200 text-left"
                >
                  <div className="flex items-center justify-between">
                    <div>
                      <h3 className="font-semibold text-gray-800">{cls.name}</h3>
                      <p className="text-sm text-gray-500">{cls.available_seats > 0 ? `${cls.available_seats} ${t("search.seatsLeft")}` : t("booking.soldOut")}</p>
                    </div>
                    <Radio className="h-5 w-5 text-travel-500" />
                  </div>
                  <div className="mt-3 text-xl font-bold text-travel-600">
                    {cls.price} {t("common.mad")}
                  </div>
                </button>
              ))}
            </div>
          </div>
        )}

        {/* Selected Class Summary */}
        {selectedClass && !showClassSelection && (
          <div className="bg-blue-50 border border-blue-200 p-4 rounded-xl mb-6 animate-fade-in-up flex items-center justify-between">
            <div className="flex items-center gap-3">
              <div className="w-10 h-10 bg-blue-100 rounded-lg flex items-center justify-center">
                <Anchor className="h-5 w-5 text-blue-600" />
              </div>
              <div>
                <p className="text-sm text-blue-700 font-medium">{t("booking.selectedClass") || "Selected Class"}</p>
                <p className="font-semibold text-blue-800">{selectedClass.name} - {selectedClass.price} {t("common.mad")}</p>
              </div>
            </div>
            <button
              type="button"
              onClick={handleClassBack}
              className="text-sm text-blue-600 hover:text-blue-700 font-medium"
            >
              {t("booking.change") || "Change"}
            </button>
          </div>
        )}

        {!showClassSelection && <div className="bg-white p-6 rounded-xl border border-gray-100 shadow-sm mb-6">
          <div className="flex items-center gap-3 mb-2">
            <div className="w-9 h-9 bg-gradient-to-br from-travel-50 to-amber-50 rounded-lg flex items-center justify-center">
              <Bus className="h-5 w-5 text-travel-500" />
            </div>
            <div>
              <h2 className="font-semibold">
                {journey.route?.name || t("booking.title")}
              </h2>
              <p className="text-sm text-gray-500 flex items-center gap-2">
                <Clock className="h-3 w-3 text-travel-400" />
                {journey.departure_date} · {journey.departure_time} → {journey.arrival_time}
                <span className="text-travel-500 font-medium">| {selectedClass?.price || classes[0]?.price || journey.route?.base_price} {t("common.mad")}/seat</span>
              </p>
            </div>
          </div>

          <div className="relative mt-6">
            {/* Live indicator + Legend */}
            <div className="flex items-center justify-between mb-4">
              <div className={`flex items-center gap-1.5 transition-opacity duration-300 ${seatsUpdated ? "opacity-100" : "opacity-70"}`}>
                <span className={`relative flex h-2 w-2 ${seatsUpdated ? "animate-ping" : ""}`}>
                  <span className={`absolute inline-flex h-full w-full rounded-full ${seatsUpdated ? "bg-green-400" : "bg-green-500"} opacity-75`} />
                </span>
                <span className="relative inline-flex h-2 w-2 rounded-full bg-green-500" />
                <span className="text-[10px] text-green-600 font-medium uppercase tracking-wider">Live</span>
              </div>
              <div className="flex items-center gap-3 text-xs">
                <div className="flex items-center gap-1.5">
                  <div className="w-3.5 h-3.5 rounded bg-gray-100 border border-gray-200" />
                  <span className="text-gray-500">Free</span>
                </div>
                <div className="flex items-center gap-1.5">
                  <div className="w-3.5 h-3.5 rounded bg-travel-500" />
                  <span className="text-gray-500">You</span>
                </div>
                <div className="flex items-center gap-1.5">
                  <div className="w-3.5 h-3.5 rounded bg-red-50 border border-red-200 flex items-center justify-center">
                    <XCircle className="h-2.5 w-2.5 text-red-300" />
                  </div>
                  <span className="text-gray-500">Taken</span>
                </div>
              </div>
            </div>

            {seatsLoading ? (
              <div className="text-center py-8 text-gray-400 text-sm">{t("common.loading")}</div>
            ) : (
              <div className="flex justify-center">
                <div className="relative bg-gray-50 border-gray-300 px-5 pt-2 pb-4 shadow-inner"
                  style={{
                    borderRadius: "60px 60px 16px 16px",
                    border: "2px solid rgb(209 213 219)",
                  }}
                >
                  {/* Windshield section */}
                  <div className="relative -mx-3 -mt-2">
                    <div className="bg-gradient-to-b from-blue-100/80 to-transparent h-14 rounded-t-[50px] flex items-center justify-center"
                      style={{ borderRadius: "58px 58px 0 0" }}
                    >
                      <div className="flex items-center gap-3 text-xs text-blue-400/70">
                        <span>{selectedClass && `${selectedClass.name} · `}{seatTotal} {t("common.seats")}</span>
                      </div>
                    </div>
                  </div>

                  {/* Passenger cabin */}
                  <div className="relative">
                    <div className="absolute left-0 top-0 bottom-0 w-0.5 bg-gray-200 rounded-full" />
                    <div className="absolute right-0 top-0 bottom-0 w-0.5 bg-gray-200 rounded-full" />

                    <div className="space-y-1.5">
                      {/* Driver row */}
                      <div className="flex items-center justify-center gap-1 mb-2">
                        <span className="w-4 text-[10px] text-gray-400 text-right mr-0.5 select-none" />
                        <div className="flex items-center gap-2 bg-amber-50 border border-amber-200 rounded-lg px-3 py-1.5 shadow-sm w-full justify-center">
                          <div className="w-5 h-5 rounded-full bg-amber-100 flex items-center justify-center">
                            <User className="w-3 h-3 text-amber-600" aria-hidden="true" />
                          </div>
                          <span className="text-xs font-medium text-amber-700">
                            {journey.bus?.driver_name || "Driver"}
                          </span>
                        </div>
                        <span className="w-4 text-[10px] text-gray-400 text-left ml-0.5 select-none" />
                      </div>

                      {seatGrid.map(({ left: leftSeats, right: rightSeats }, rowIdx) => {
                        const rowNum = rowIdx + 1
                        const renderSeatBtn = (seat: string) => {
                          const isSelected = selectedSeats.includes(seat)
                          const isTaken = isSeatTaken(seat)
                          return (
                            <button
                              key={seat}
                              type="button"
                              disabled={isTaken}
                              title={seat}
                              aria-label={seat}
                              onClick={() => {
                                if (isTaken) return
                                if (isSelected) {
                                  // Deselect: clear this seat from whichever passenger has it
                                  const idx = passengers.findIndex((p) => p.seat === seat)
                                  if (idx >= 0) updatePassenger(idx, "seat", "")
                                } else {
                                  // Select: assign to first passenger without a seat
                                  // On a boat everybody already has a seat: move the last passenger
                                  const emptyIdx = passengers.findIndex((p) => !p.seat)
                                  const idx = emptyIdx < 0 && selectedClass ? passengers.length - 1 : emptyIdx
                                  if (idx >= 0) {
                                    updatePassenger(idx, "seat", seat)
                                  }
                                }
                              }}
                              className={`w-9 h-9 rounded-lg text-xs font-medium transition-all duration-150 ${
                                isTaken
                                  ? "bg-red-50 text-red-300 border border-red-100 cursor-not-allowed opacity-70"
                                  : isSelected
                                    ? "bg-travel-500 text-white shadow-md shadow-travel-200 scale-105"
                                    : "bg-white text-gray-600 border border-gray-200 hover:border-travel-300 hover:shadow-sm hover:bg-travel-50/50 active:scale-95"
                              }`}
                            >
                              {isTaken ? <XCircle className="h-3 w-3 mx-auto" /> : selectedClass ? seat.split("-").pop() : seat.slice(-1)}
                            </button>
                          )
                        }

                        return (
                          <div key={rowNum} className="flex items-center justify-center gap-1">
                            <span className="w-4 text-[10px] text-gray-400 text-right mr-0.5 select-none">{rowNum}</span>
                            <div className="flex gap-1">
                              {leftSeats.map((s) => renderSeatBtn(s))}
                            </div>
                            <div className="w-4 flex items-center justify-center select-none">
                              <div className="w-0.5 h-4 bg-gray-200 rounded-full" />
                            </div>
                            <div className="flex gap-1">
                              {rightSeats.map((s) => renderSeatBtn(s))}
                            </div>
                          </div>
                        )
                      })}
                    </div>

                    <div className="flex items-center justify-center gap-6 mt-3 pt-2 border-t border-dashed border-gray-200">

                      <div className="flex items-center gap-1.5 text-[10px] text-gray-400">
                        {seatsFree} {t("booking.free")} / {seatTotal} {t("common.seats")}
                      </div>
                    </div>
                  </div>

                  <div className="absolute -bottom-1 left-4 right-4 h-2 bg-gray-200/50 blur-sm rounded-full" />
                </div>
              </div>
            )}
          </div>
        </div>}

        {/* Passenger Form */}
        <form onSubmit={handleSubmit} className="bg-white p-6 rounded-xl border border-gray-100 shadow-sm">
          <div className="flex items-center gap-2 mb-4">
            <User className="h-5 w-5 text-travel-500" />
            <h2 className="font-semibold">{t("booking.passengerDetails")}</h2>
          </div>

          {!isAuthenticated && (
            <div className="grid md:grid-cols-2 gap-4 mb-4 pb-4 border-b border-gray-100">
              <div>
                <label htmlFor="guest-email" className="text-sm font-medium text-gray-700">{t("booking.guestEmail")}</label>
                <div className="relative mt-1">
                  <Mail className="absolute left-3 top-1/2 -translate-y-1/2 h-4 w-4 text-gray-400" />
                  <input id="guest-email" name="guest_email" required value={guestEmail} onChange={(e) => setGuestEmail(e.target.value)}
                    className="w-full pl-10 pr-3 py-2 border border-gray-200 rounded-xl outline-none focus:ring-2 focus:ring-travel-400 focus:border-transparent bg-gray-50/50 transition-all duration-200"
                    placeholder="guest@example.com" />
                </div>
              </div>
              <div>
                <label htmlFor="guest-name" className="text-sm font-medium text-gray-700">{t("booking.guestName")}</label>
                <div className="relative mt-1">
                  <User className="absolute left-3 top-1/2 -translate-y-1/2 h-4 w-4 text-gray-400" />
                  <input id="guest-name" name="guest_name" required value={guestName} onChange={(e) => setGuestName(e.target.value)}
                    className="w-full pl-10 pr-3 py-2 border border-gray-200 rounded-xl outline-none focus:ring-2 focus:ring-travel-400 focus:border-transparent bg-gray-50/50 transition-all duration-200"
                    placeholder="John Doe" />
                </div>
              </div>
            </div>
          )}

          {passengers.map((p, i) => (
            <div key={i} className="grid md:grid-cols-3 gap-3 mb-3 p-3 bg-gradient-to-r from-travel-50/50 to-amber-50/50 rounded-xl border border-travel-100/50">
              <div>
                <label className="text-xs text-gray-500">{t("booking.seat")}</label>
                <p className="font-medium text-travel-600">{p.seat || "—"}</p>
              </div>
              <div>
                <label htmlFor={"passenger-name-" + i} className="text-xs text-gray-500">{t("booking.passengerName")}</label>
                <input id={"passenger-name-" + i} name={"passenger_name_" + i} required value={p.name} onChange={(e) => updatePassenger(i, "name", e.target.value)}
                  className="w-full px-2 py-1 border border-gray-200 rounded-lg text-sm outline-none focus:ring-1 focus:ring-travel-400 bg-white transition-all duration-200" />
              </div>
              <div className="flex items-end gap-2">
                <div className="flex-1">
                  <label htmlFor={"passenger-phone-" + i} className="text-xs text-gray-500">Phone</label>
                  <input id={"passenger-phone-" + i} name={"passenger_phone_" + i} value={p.phone} onChange={(e) => updatePassenger(i, "phone", e.target.value)}
                    className="w-full px-2 py-1 border border-gray-200 rounded-lg text-sm outline-none focus:ring-1 focus:ring-travel-400 bg-white transition-all duration-200" />
                </div>
                {passengers.length > 1 && (
                  <button type="button" onClick={() => removePassenger(i)} className="text-red-400 text-xs pb-1 hover:text-red-500 transition-colors">Remove</button>
                )}
              </div>
            </div>
          ))}
          <button type="button" onClick={addPassenger} disabled={classIsFull} className="disabled:opacity-50 disabled:cursor-not-allowed text-sm text-travel-500 hover:text-travel-600 font-medium transition-colors">
            {t("booking.addPassenger")}
          </button>

          <div className="mt-6 pt-4 border-t border-gray-100 flex items-center justify-between">
            <div>
              <p className="text-sm text-gray-500">{t("booking.total")}: {passengers.length} {t("booking.tickets")}</p>
              <p className="text-xl font-bold text-gradient">
                {((selectedClass?.price || journey.route?.base_price || 0) * passengers.length)} {t("common.mad")}
              </p>
            </div>
            <button type="submit" disabled={loading}
              className="flex items-center gap-2 bg-gradient-to-r from-travel-500 to-rose-500 text-white px-6 py-2.5 rounded-xl font-medium
                hover:from-travel-600 hover:to-rose-600 transition-all duration-200 disabled:opacity-50 shadow-md shadow-travel-200/50 active:scale-[0.98]">
              <CreditCard className="h-4 w-4" /> {loading ? t("booking.processing") : t("booking.confirmBooking")}
            </button>
          </div>
        </form>
      </div>

      {/* Summary sidebar */}
      <div className="bg-white p-6 rounded-xl border border-gray-100 shadow-sm h-fit sticky top-24">
        <div className="flex items-center gap-2 mb-4">
          <MapPin className="h-4 w-4 text-travel-500" />
          <h3 className="font-semibold">{t("booking.tripSummary")}</h3>
        </div>
        <div className="space-y-3 text-sm text-gray-600">
          <div className="flex items-center gap-2 p-2 -mx-2 rounded-lg bg-gradient-to-r from-travel-50/50 to-amber-50/50">
            <MapPin className="h-4 w-4 text-travel-400 shrink-0" />
            <div>
              <p className="font-medium text-gray-800">{journey.route?.name || "—"}</p>
            </div>
          </div>
          <p><span className="font-medium">{t("search.date")}:</span> {journey.departure_date}</p>
          <p><span className="font-medium">{t("booking.time")}:</span> {journey.departure_time} → {journey.arrival_time}</p>
          {selectedClass && (
            <p><span className="font-medium">{t("booking.class") || "Class"}:</span> {selectedClass.name}</p>
          )}
          <p><span className="font-medium">{t("booking.seats")}:</span> {selectedSeats.join(", ") || t("booking.noneSelected")}</p>
          <div className="pt-3 border-t border-gray-100">
            <p className="text-lg font-bold text-gradient">{((selectedClass?.price || journey.route?.base_price || 0) * passengers.length)} {t("common.mad")}</p>
          </div>
        </div>
      </div>
    </div>
  )
}
