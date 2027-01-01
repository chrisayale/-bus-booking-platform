import { useTranslate } from "../hooks/useTranslate"

interface Props {
  names: string[]
  /** Price typed for each class name; "" means the class is not sold on this route. */
  prices: Record<string, string>
  onChange: (prices: Record<string, string>) => void
}

export default function ClassPriceInputs({ names, prices, onChange }: Props) {
  const { t } = useTranslate()
  return (
    <div className="grid sm:grid-cols-2 lg:grid-cols-3 gap-3">
      {names.map((name) => (
        <label key={name} className="block p-3 bg-purple-50 border border-purple-100 rounded-lg">
          <span className="text-sm font-medium text-purple-800">{name}</span>
          <span className="mt-1 flex items-center gap-2">
            <input
              type="number"
              min={0.01}
              step={0.01}
              value={prices[name] ?? ""}
              onChange={(e) => onChange({ ...prices, [name]: e.target.value })}
              className="w-full px-3 py-2 border border-gray-300 rounded-lg outline-none focus:ring-2 focus:ring-purple-500 bg-white"
            />
            <span className="text-sm text-gray-500">{t("common.mad")}</span>
          </span>
        </label>
      ))}
    </div>
  )
}
