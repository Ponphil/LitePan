export interface AdminListColumn {
  key: string;
  label: string;
  width?: string;
  mobileWidth?: string;
  minWidth?: string;
  mobileMinWidth?: string;
  align?: "left" | "center" | "right";
  hideOnMobile?: boolean;
  truncate?: boolean;
  headerClass?: string;
  cellClass?: string;
}
