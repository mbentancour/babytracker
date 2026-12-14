import { useEffect, useRef } from "react";
import { Icons } from "./Icons";
import { useI18n } from "../utils/i18n";

const FOCUSABLE =
  'a[href], button:not([disabled]), input:not([disabled]), select:not([disabled]), textarea:not([disabled]), summary, [tabindex]:not([tabindex="-1"])';

// trapTab keeps Tab and Shift+Tab inside a modal dialog (el, which needs
// tabIndex={-1}): past the last control focus wraps to the first and back,
// focus that is outside the dialog (on <body> after the focused control was
// disabled or removed) comes back in, and with every control disabled the
// dialog itself holds focus.
export function trapTab(e, el) {
  const nodes = Array.from(el.querySelectorAll(FOCUSABLE)).filter((n) => n.offsetParent !== null);
  const first = nodes[0];
  const last = nodes[nodes.length - 1];
  const active = document.activeElement;
  let target = null;
  if (!first) target = el;
  else if (!el.contains(active)) target = e.shiftKey ? last : first;
  // At or before the first control (e.g. a focused heading), or at or after
  // the last one, the browser would move focus out of the dialog.
  else if (e.shiftKey && (active === first || active.compareDocumentPosition(first) & Node.DOCUMENT_POSITION_FOLLOWING)) target = last;
  else if (!e.shiftKey && (active === last || active.compareDocumentPosition(last) & Node.DOCUMENT_POSITION_PRECEDING)) target = first;
  if (target) {
    e.preventDefault();
    target.focus();
  }
}

// The class names on the dialog and on the form controls below (and --tone,
// a button's colour) are hooks for a UI that wants to restyle them; their own
// look is the inline styles.
export default function Modal({ title, children, onClose, headerAction }) {
  const { t } = useI18n();
  const dialogRef = useRef(null);
  const contentRef = useRef(null);
  const restoreFocusRef = useRef(null);
  // Hold the latest onClose in a ref so the mount-only effect below can call
  // it without re-running (which would re-steal focus to the first field on
  // every render if the parent passes a fresh onClose identity).
  const onCloseRef = useRef(onClose);
  onCloseRef.current = onClose;

  useEffect(() => {
    // Remember what had focus so we can restore it when the modal closes.
    restoreFocusRef.current = document.activeElement;
    const el = dialogRef.current;
    // Move focus to the first field in the content (so a form is ready to
    // type into), falling back to the dialog itself. Deliberately not the
    // header's close button, which is the first focusable in DOM order.
    // On touch devices, focus the dialog instead: focusing a field while the
    // opening tap's gesture is still active makes the browser activate it —
    // a select pops its dropdown, an input raises the keyboard — so the tap
    // appears to "fall through" into the form.
    if (el) {
      const coarsePointer = window.matchMedia?.("(pointer: coarse)")?.matches;
      const first = coarsePointer ? null : contentRef.current?.querySelector(FOCUSABLE);
      (first || el).focus();
    }

    const onKey = (e) => {
      if (e.key === "Escape") {
        onCloseRef.current?.();
        return;
      }
      if (e.key === "Tab" && el) trapTab(e, el);
    };
    document.addEventListener("keydown", onKey);
    return () => {
      document.removeEventListener("keydown", onKey);
      // Restore focus to the element that opened the modal.
      const prev = restoreFocusRef.current;
      if (prev && typeof prev.focus === "function") prev.focus();
    };
    // Mount-only: focus capture/restore and the listener must run exactly once.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  return (
    <div
      className="modal-overlay"
      style={{
        position: "fixed",
        inset: 0,
        background: "rgba(0,0,0,0.6)",
        backdropFilter: "blur(4px)",
        display: "flex",
        alignItems: "center",
        justifyContent: "center",
        zIndex: 1000,
        padding: 20,
      }}
      onClick={onClose}
    >
      <div
        ref={dialogRef}
        className="modal-dialog"
        role="dialog"
        aria-modal="true"
        aria-label={typeof title === "string" ? title : undefined}
        tabIndex={-1}
        style={{
          background: "var(--card-bg)",
          border: "1px solid var(--border)",
          borderRadius: 16,
          width: "100%",
          maxWidth: 400,
          // Cap the dialog at the overlay's height and scroll the content
          // below a fixed header. Without it a form taller than the window
          // is centered past both edges of the fixed overlay, where nothing
          // can scroll it into view.
          maxHeight: "100%",
          display: "flex",
          flexDirection: "column",
          overflow: "hidden",
        }}
        onClick={(e) => e.stopPropagation()}
      >
        <div
          className="modal-head"
          style={{
            display: "flex",
            alignItems: "center",
            justifyContent: "space-between",
            padding: "16px 20px",
            borderBottom: "1px solid var(--border)",
            flexShrink: 0,
          }}
        >
          <div style={{ display: "flex", alignItems: "center", gap: 10, flex: 1, minWidth: 0 }}>
            <span className="modal-title" style={{ fontSize: 15, fontWeight: 600, color: "var(--text)", overflow: "hidden", textOverflow: "ellipsis", whiteSpace: "nowrap" }}>
              {title}
            </span>
            {headerAction}
          </div>
          <button
            className="modal-close"
            onClick={onClose}
            aria-label={t("general.close")}
            style={{
              background: "none",
              border: "none",
              color: "var(--text-muted)",
              cursor: "pointer",
              padding: 4,
            }}
          >
            <Icons.X />
          </button>
        </div>
        <div ref={contentRef} className="modal-content" style={{ padding: "20px", overflowY: "auto", overscrollBehavior: "contain" }}>{children}</div>
      </div>
    </div>
  );
}

export function FormField({ label, children }) {
  return (
    <div className="form-field" style={{ marginBottom: 14 }}>
      <label
        className="form-field-label"
        style={{
          display: "block",
          fontSize: 12,
          fontWeight: 500,
          color: "var(--text-muted)",
          marginBottom: 6,
          textTransform: "uppercase",
          letterSpacing: "0.03em",
        }}
      >
        {label}
      </label>
      {children}
    </div>
  );
}

export function FormInput({ type = "text", ...props }) {
  return (
    <input
      type={type}
      {...props}
      className={props.className ? `form-input ${props.className}` : "form-input"}
      style={{
        width: "100%",
        padding: "10px 12px",
        borderRadius: 10,
        border: "1px solid var(--border)",
        background: "var(--bg)",
        color: "var(--text)",
        fontSize: 14,
        fontFamily: "inherit",
        outline: "none",
        ...props.style,
      }}
    />
  );
}

export function FormSelect({ options, ...props }) {
  return (
    <select
      {...props}
      className={props.className ? `form-input ${props.className}` : "form-input"}
      style={{
        width: "100%",
        padding: "10px 12px",
        borderRadius: 10,
        border: "1px solid var(--border)",
        background: "var(--bg)",
        color: "var(--text)",
        fontSize: 14,
        fontFamily: "inherit",
        outline: "none",
        ...props.style,
      }}
    >
      {options.map((o) => (
        <option key={o.value} value={o.value}>
          {o.label}
        </option>
      ))}
    </select>
  );
}

export function FormButton({ children, color, ...props }) {
  return (
    <button
      {...props}
      className={props.className ? `form-button ${props.className}` : "form-button"}
      style={{
        "--tone": color || "#F59E0B",
        width: "100%",
        padding: "12px 20px",
        borderRadius: 12,
        border: "none",
        background: color || "#F59E0B",
        color: "#000",
        fontSize: 14,
        fontWeight: 700,
        cursor: "pointer",
        fontFamily: "inherit",
        transition: "opacity 0.2s",
        ...props.style,
      }}
    >
      {children}
    </button>
  );
}

export function FormDeleteButton({ onDelete }) {
  const { t } = useI18n();
  return (
    <button
      type="button"
      className="form-delete-btn"
      onClick={() => {
        if (confirm(t("form.deleteConfirm"))) onDelete();
      }}
    >
      {t("form.delete")}
    </button>
  );
}
