export type OverviewPeriod = "7d" | "30d" | "12w" | "12m"

/** Answer of GET /analytics/overview. Dates are local to the agency, without a time zone. */
export interface Overview {
  updated_at: string
  today: string
  start: string
  collected: number
  collected_before: number
  booked: number
  booked_before: number
  seats_offered: number
  seats_filled: number
  to_collect: number
  to_collect_tickets: number
  to_collect_soon: number
  overdue_journeys: number
  trend: TrendPoint[]
  methods: MethodTotal[]
  tickets: TicketBreakdown
  routes: RouteTotal[]
  departures: Departure[]
  fleet: { vehicles: number; active_vehicles: number; routes: number; upcoming: number }
}

export interface TrendPoint {
  start: string
  end: string
  amount: number
  tickets: number
}

export interface MethodTotal {
  method: "cash" | "mobile_money" | "card" | "unknown"
  amount: number
  tickets: number
}

export interface TicketBreakdown {
  active: number
  checked_in: number
  missed: number
  cancelled: number
}

export interface RouteTotal {
  id: string
  origin: string
  destination: string
  amount: number
  tickets: number
}

export interface Departure {
  id: string
  origin: string
  destination: string
  vehicle: string
  vehicle_type: string
  departs_at: string
  status: "scheduled" | "boarding"
  late: boolean
  booked: number
  seats: number
  to_collect: number
}
