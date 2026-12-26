export interface CrossTransferTreeNode {
  type: "dir" | "file";
  id: string;
  name: string;
  rel_path?: string;
  rel_dir?: string;
  size?: number;
  hash?: string;
  eligible?: boolean;
  children?: CrossTransferTreeNode[];
  open?: boolean;
  reuse?: boolean | null;
  state?: "run";
  transferred?: boolean;
  skipped?: boolean;
  relay?: boolean;
  transferError?: string;
}
