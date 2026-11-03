import type { ReactNode } from "react";
import { useI18n } from "../../i18n";
import { IconButton, ScreenHeader } from "../../ui/primitives";

/** Every settings page returns to its parent rather than opening the drawer. */
export function SettingsHeader({ title, back = "#/settings", onBack, actions }: { title: string; back?: string; onBack?: () => void; actions?: ReactNode }) {
  const { t } = useI18n();
  const leave = onBack ?? (() => { location.hash = back; });
  return <ScreenHeader title={title} actions={actions} leading={<IconButton icon="back" label={t.engines.form.back} onClick={leave} />} />;
}
