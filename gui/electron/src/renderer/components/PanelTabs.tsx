import { useRef, useState, type DragEvent } from "react";
import { reorderTabs } from "../../shared/tab-layout";
import { Icon } from "./Icon";

const panelTabDragType = "application/x-channelterm-panel-tab";

function insertionSide(event: DragEvent<HTMLButtonElement>) {
  const { left, width } = event.currentTarget.getBoundingClientRect();
  return event.clientX < left + width / 2 ? "before" : "after";
}

/** Bottom panel tabs with local pointer and keyboard reordering. */
export function PanelTabs<T extends string>({
  id,
  order,
  messages,
  selected,
  onSelect,
  onReorder,
  label,
  closeLabel,
  onClose,
  t,
}: {
  id: string;
  order: readonly T[];
  messages: Record<T, string>;
  selected: T;
  onSelect: (id: T) => void;
  onReorder: (order: readonly T[]) => void;
  label: string;
  closeLabel: string;
  onClose: () => void;
  t: (id: string) => string;
}) {
  const buttons = useRef(new Map<T, HTMLButtonElement>());
  const dragging = useRef<T | undefined>(undefined);
  const [drop, setDrop] = useState<{ tab: T; side: "before" | "after" }>();
  function move(source: T, target: T, side: "before" | "after") {
    const tabs = order.map((id) => ({ id }));
    onReorder(reorderTabs(tabs, source, target, side).map(({ id }) => id));
  }
  function clearDrag() {
    dragging.current = undefined;
    setDrop(undefined);
  }
  return (
    <div className="panel-header">
      <div role="tablist" aria-label={label}>
        {order.map((tab, index) => (
          <button
            key={tab}
            type="button"
            ref={(button) => {
              if (button) buttons.current.set(tab, button);
              else buttons.current.delete(tab);
            }}
            role="tab"
            id={`${id}-tab-${tab}`}
            aria-controls={`${id}-content-${tab}`}
            aria-selected={selected === tab}
            tabIndex={selected === tab ? 0 : -1}
            title={t(messages[tab])}
            aria-description={t("tab.reorderHint")}
            draggable
            data-drop={drop?.tab === tab ? drop.side : undefined}
            onDragStart={(event) => {
              dragging.current = tab;
              event.dataTransfer.effectAllowed = "move";
              event.dataTransfer.setData(panelTabDragType, tab);
            }}
            onDragOver={(event) => {
              // Only a drag started in this strip can change its order.
              if (!dragging.current) return;
              event.preventDefault();
              event.stopPropagation();
              event.dataTransfer.dropEffect = "move";
              const side = insertionSide(event);
              setDrop((previous) =>
                tab === dragging.current
                  ? undefined
                  : previous?.tab === tab && previous.side === side
                    ? previous
                    : { tab, side },
              );
            }}
            onDragLeave={(event) => {
              if (
                !(event.relatedTarget instanceof Node) ||
                !event.currentTarget.contains(event.relatedTarget)
              )
                setDrop((previous) =>
                  previous?.tab === tab ? undefined : previous,
                );
            }}
            onDrop={(event) => {
              const source = dragging.current;
              if (!source) return;
              event.preventDefault();
              event.stopPropagation();
              clearDrag();
              if (
                source !== tab &&
                event.dataTransfer.getData(panelTabDragType) === source
              )
                move(source, tab, insertionSide(event));
            }}
            onDragEnd={clearDrag}
            onClick={() => onSelect(tab)}
            onKeyDown={(event) => {
              if (
                event.nativeEvent.isComposing ||
                event.keyCode === 229 ||
                event.altKey ||
                event.ctrlKey ||
                event.metaKey
              )
                return;
              if (
                event.shiftKey &&
                (event.key === "ArrowLeft" || event.key === "ArrowRight")
              ) {
                event.preventDefault();
                const left = event.key === "ArrowLeft";
                const neighbor = order[index + (left ? -1 : 1)];
                if (neighbor) move(tab, neighbor, left ? "before" : "after");
                return;
              }
              const last = order.length - 1;
              const next =
                event.key === "Home"
                  ? 0
                  : event.key === "End"
                    ? last
                    : event.key === "ArrowLeft"
                      ? index === 0
                        ? last
                        : index - 1
                      : event.key === "ArrowRight"
                        ? index === last
                          ? 0
                          : index + 1
                        : -1;
              const target = order[next];
              if (!target) return;
              event.preventDefault();
              onSelect(target);
              buttons.current.get(target)?.focus();
            }}
          >
            <span>{t(messages[tab])}</span>
          </button>
        ))}
      </div>
      <button
        type="button"
        className="quiet icon-button"
        aria-label={closeLabel}
        title={closeLabel}
        onClick={onClose}
      >
        <Icon name="close" />
      </button>
    </div>
  );
}
