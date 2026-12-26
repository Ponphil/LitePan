export interface CoverFrame {
  id: string;
  time_ms: number;
  url: string;
}

export interface CoverFile {
  id: string;
  account_id: number;
  file_id: string;
  parent_id: string;
  target_parent_id: string;
  target_path: string;
  name: string;
  size: number;
  status?: string;
  error?: string;
  duration_ms?: number;
  frames: CoverFrame[];
}

export interface CoverStyle {
  shape: "slant" | "straight";
  height: number;
  panel_color: string;
  opacity: number;
  text_color: string;
  packaged: boolean;
}

export interface CoverRuntime {
  enabled: boolean;
  ready: boolean;
  error?: string;
  manual_path: string;
  auto_download_available: boolean;
}

export interface CoverAccount {
  id: number;
  name: string;
  driver_type: string;
  driver_card_name?: string;
  driver_card_color?: string;
  driver_card_logo?: string;
}

export interface PluginFrameData {
  time_ms: number;
  data_base64: string;
}

export interface PluginExtractData {
  duration_ms: number;
  frames?: PluginFrameData[];
}

export interface PluginUploadData {
  conflict?: boolean;
  filename?: string;
  file_id?: string;
  parent_id?: string;
  size?: number;
}
