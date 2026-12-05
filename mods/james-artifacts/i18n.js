import { shared } from "herdr";

export function tr(key, vars) {
  const dict = shared("james.i18n.dict") ?? {};
  let s = dict[key] ?? key;
  if (vars) {
    for (const [k, v] of Object.entries(vars)) {
      s = s.replaceAll(`{${k}}`, String(v));
    }
  }
  return s;
}
