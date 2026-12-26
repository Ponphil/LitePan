import type {
  AutomationAction,
  AutomationStatus,
  AutomationTriggerConfig,
  AutomationTriggerType,
  AutomationValidationIssue,
} from "@/api/automation";

export type AutomationUiTriggerType = AutomationTriggerType | "external_event" | "";

export interface AutomationActionDraft extends Omit<AutomationAction, "params"> {
  params: Record<string, any>;
}

export interface AutomationForm {
  name: string;
  trigger_type: AutomationUiTriggerType;
  trigger_config: AutomationTriggerConfig;
  status: AutomationStatus;
  actions: AutomationActionDraft[];
}

export interface AutomationSortableActionItem {
  index: number;
  action: AutomationActionDraft;
}

export interface AutomationDragGhost {
  visible: boolean;
  type: string;
  title: string;
  sub: string;
  x: number;
  y: number;
  width: number;
}

export interface AutomationFlowItem {
  type: "trigger" | "action";
  order?: number;
  title: string;
  meta?: string;
  condition?: string;
  issue?: AutomationValidationIssue | null;
  actionIndex?: number;
}

export interface AutomationChoiceItem {
  value: string;
  label: string;
  icon: string;
  desc?: string;
}

export interface AutomationChoiceGroup {
  id?: string;
  name?: string;
  items?: AutomationChoiceItem[];
}

export interface AutomationSelectOption {
  value: string | number | boolean;
  label: string;
  description?: string;
  disabled?: boolean;
  tag?: string;
}
