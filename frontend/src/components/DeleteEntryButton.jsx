import { useI18n } from "../utils/i18n";

// The small "x" at the end of a row in a list of entries. It asks before it
// deletes: it is small, it sits where a thumb scrolls, and an entry that has
// been deleted cannot be brought back.
export default function DeleteEntryButton({ onDelete }) {
  const { t } = useI18n();
  return (
    <button
      type="button"
      className="delete-entry-btn"
      title={t("general.delete")}
      aria-label={t("general.delete")}
      onClick={() => {
        if (confirm(t("form.deleteConfirm"))) onDelete();
      }}
    >x</button>
  );
}
