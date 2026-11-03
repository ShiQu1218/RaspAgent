import { createContext, useContext, useEffect, useState, type ReactNode } from "react";
import { en, type Messages } from "./en";
import { zhTW } from "./zh-TW";

type Lang = "en" | "zh-TW";
const STORAGE_KEY = "language";

function initialLang(): Lang {
  const saved = localStorage.getItem(STORAGE_KEY);
  if (saved === "en" || saved === "zh-TW") return saved;
  return navigator.language.toLowerCase().startsWith("zh") ? "zh-TW" : "en";
}

const I18nContext = createContext<{ t: Messages; lang: Lang; toggle: () => void } | null>(null);

export function I18nProvider({ children }: { children: ReactNode }) {
  const [lang, setLang] = useState(initialLang);
  useEffect(() => {
    document.documentElement.lang = lang;
  }, [lang]);
  const toggle = () => {
    const next = lang === "en" ? "zh-TW" : "en";
    localStorage.setItem(STORAGE_KEY, next);
    setLang(next);
  };
  return (
    <I18nContext.Provider value={{ t: lang === "en" ? en : zhTW, lang, toggle }}>{children}</I18nContext.Provider>
  );
}

export function useI18n() {
  const value = useContext(I18nContext);
  if (!value) throw new Error("useI18n must be used inside I18nProvider");
  return value;
}

export function fill(template: string, values: Record<string, string>) {
  return template.replace(/\{(\w+)\}/g, (_, key: string) => values[key] ?? "");
}
