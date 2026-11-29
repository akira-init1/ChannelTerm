import { useEffect, useState, type ReactNode } from "react";
import { SidebarResizer } from "./SidebarResizer";
import { PanelTabs } from "./PanelTabs";
import type { BottomPanelTab } from "../../shared/workspace";

const tabMessages: Record<BottomPanelTab, string> = {
  transfers: "file.transfers",
  status: "view.status",
  activity: "activity.title",
};

/** Hidden tabs stay mounted so transfer confirmation and progress keep their lifetime. */
export function BottomPanel({
  height,
  onHeight,
  visible,
  tab,
  onTab,
  tabOrder,
  onTabOrder,
  onClose,
  t,
  children,
  status,
  activity,
}: {
  height: number;
  onHeight: (height: number) => void;
  visible: boolean;
  tab: BottomPanelTab;
  onTab: (tab: BottomPanelTab) => void;
  tabOrder: readonly BottomPanelTab[];
  onTabOrder: (order: readonly BottomPanelTab[]) => void;
  onClose: () => void;
  t: (id: string) => string;
  children: ReactNode;
  status: ReactNode;
  activity: ReactNode;
}) {
  const [viewportHeight, setViewportHeight] = useState(innerHeight);
  useEffect(() => {
    const resize = () => setViewportHeight(innerHeight);
    window.addEventListener("resize", resize);
    return () => window.removeEventListener("resize", resize);
  }, []);
  const maximum = Math.max(100, Math.floor((viewportHeight - 56) * 0.45));
  return (
    <section
      id="bottom-panel"
      className="bottom-panel"
      hidden={!visible}
      style={{ height: Math.min(height, maximum) }}
      aria-label={t("view.panel")}
    >
      {visible && (
        <SidebarResizer
          width={Math.min(height, maximum)}
          minimum={100}
          maximum={maximum}
          defaultWidth={220}
          edge="top"
          controls="bottom-panel"
          label={t("panel.resize")}
          hint={t("view.resizeSidebarHelp")}
          onResize={onHeight}
        />
      )}
      <PanelTabs
        id="panel"
        order={tabOrder}
        messages={tabMessages}
        selected={tab}
        onSelect={onTab}
        onReorder={onTabOrder}
        label={t("view.panel")}
        closeLabel={t("panel.close")}
        onClose={onClose}
        t={t}
      />
      <div
        role="tabpanel"
        id="panel-content-transfers"
        aria-labelledby="panel-tab-transfers"
        hidden={tab !== "transfers"}
        tabIndex={0}
      >
        {children}
      </div>
      <div
        role="tabpanel"
        id="panel-content-status"
        aria-labelledby="panel-tab-status"
        hidden={tab !== "status"}
        tabIndex={0}
      >
        {visible && tab === "status" ? status : null}
      </div>
      <div
        role="tabpanel"
        id="panel-content-activity"
        aria-labelledby="panel-tab-activity"
        hidden={tab !== "activity"}
        tabIndex={0}
      >
        {visible && tab === "activity" ? activity : null}
      </div>
    </section>
  );
}
