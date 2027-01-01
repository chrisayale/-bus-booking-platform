import type { Bus, Route } from "../types"

/** Same rule as the API: "Vip " and "VIP" are the same class. */
export const classKey = (name: string) => name.replace(/\s+/g, "").toUpperCase()

/** Distinct class names of all the boats of a fleet. */
export function fleetClassNames(buses: Bus[]): string[] {
  const names = new Map<string, string>()
  for (const bus of buses) {
    if (bus.vehicle_type !== "bateau") continue
    for (const cls of bus.classes ?? []) {
      if (!names.has(classKey(cls.name))) names.set(classKey(cls.name), cls.name)
    }
  }
  return [...names.values()]
}

/** Price of a class on a route, or 0 when the route has none for it. */
export function routeClassPrice(route: Route | undefined, className: string): number {
  return route?.class_prices?.find((cp) => classKey(cp.class_name) === classKey(className))?.price ?? 0
}
