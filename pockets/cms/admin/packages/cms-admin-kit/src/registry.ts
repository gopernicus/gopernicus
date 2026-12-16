// The editor for each core field kind (content.FieldKind). Hosts and plugins
// extend it: { ...coreEditors, "acme/map": { component: MapEditor } }.

import type { EditorRegistry } from "./context.tsx";
import { BlocksEditor } from "./editors/BlocksEditor.tsx";
import { LinkEditor } from "./editors/LinkEditor.tsx";
import { ListEditor } from "./editors/ListEditor.tsx";
import { ImageEditor, RelationEditor } from "./editors/pickers.tsx";
import { RichTextEditor } from "./editors/RichTextEditor.tsx";
import { BoolEditor, DateEditor, NumberEditor, SelectEditor, TextEditor } from "./editors/simple.tsx";

export const coreEditors: EditorRegistry = {
  text: { component: TextEditor },
  richtext: { component: RichTextEditor },
  number: { component: NumberEditor },
  bool: { component: BoolEditor },
  date: { component: DateEditor },
  image: { component: ImageEditor },
  relation: { component: RelationEditor },
  link: { component: LinkEditor, group: true },
  select: { component: SelectEditor },
  list: { component: ListEditor, group: true },
  blocks: { component: BlocksEditor, group: true },
};
