import { createContext, useContext, useEffect, useRef, useState, type ReactElement, type ReactNode } from "react";
import { useI18n } from "../i18n";
import { IconButton } from "../ui/primitives";
import { DrawerContent } from "./Drawer";
import type { Route } from "./routes";

const WIDE = "(min-width: 1024px)";

function useIsWide(): boolean {
  const [wide, setWide] = useState(() => matchMedia(WIDE).matches);
  useEffect(() => {
    const query = matchMedia(WIDE);
    const onChange = () => setWide(query.matches);
    query.addEventListener("change", onChange);
    return () => query.removeEventListener("change", onChange);
  }, []);
  return wide;
}

const DrawerButtonContext = createContext<ReactElement | null>(null);

/** The button that opens the drawer, or null where the drawer is always visible. Pass it to ScreenHeader's menuButton. */
export function useDrawerButton(): ReactElement | null {
  return useContext(DrawerButtonContext);
}

function DrawerOverlay({ route, onClose }: { route: Route; onClose: () => void }) {
  const dialog = useRef<HTMLDialogElement>(null);
  useEffect(() => {
    const element = dialog.current;
    if (element && !element.open) element.showModal();
  }, []);
  return (
    <dialog
      ref={dialog}
      className="drawer-dialog"
      onCancel={(event) => {
        event.preventDefault();
        onClose();
      }}
      onClick={(event) => {
        // A click whose target is the dialog itself landed on the backdrop.
        if (event.target === dialog.current) onClose();
      }}
    >
      <DrawerContent route={route} onNavigate={onClose} />
    </dialog>
  );
}

export function Shell({ route, children }: { route: Route; children: ReactNode }) {
  const { t } = useI18n();
  const wide = useIsWide();
  const [open, setOpen] = useState(false);

  // First-run setup is a full-screen flow.
  if (route.name === "welcome") return <main className="app-main">{children}</main>;

  const drawerButton = wide ? null : (
    <IconButton icon="menu" label={t.shell.openMenu} data-testid="open-drawer" onClick={() => setOpen(true)} />
  );

  return (
    <div className="app">
      {/* The topology editor is a builder screen with its own top bar and no global navigation. */}
      {wide && route.name !== "topology" && (
        <div className="drawer-sidebar">
          <DrawerContent route={route} onNavigate={() => undefined} />
        </div>
      )}
      {!wide && open && <DrawerOverlay route={route} onClose={() => setOpen(false)} />}
      <div className="app-main">
        <DrawerButtonContext.Provider value={drawerButton}>{children}</DrawerButtonContext.Provider>
      </div>
    </div>
  );
}
