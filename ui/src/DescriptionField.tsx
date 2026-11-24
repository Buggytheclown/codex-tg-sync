import { BoardTextArea } from "./controls";
import { Field } from "./forms";

export function DescriptionField({ value, onChange }: { value: string; onChange: (value: string) => void }) {
  return <Field label="Description" className="overview-description">
    <BoardTextArea minRows={3} value={value} onChange={event => onChange(event.target.value)} />
  </Field>;
}
