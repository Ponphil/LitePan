package mediaorganize

func NormalizeTaskConfig(config map[string]any) map[string]any {
	defaults := map[string]any{
		"task_name":              "",
		"account_id":             "",
		"target_directory":       "",
		"target_directory_id":    "",
		"action_type":            "move",
		"target_root":            "",
		"target_root_id":         "",
		"media_type":             "auto",
		"rename_marker":          "",
		"season_folder_template": "Season {season:02d}",
		"use_tmdb":               true,
		"overwrite_existing":     false,
		"recursive":              true,
	}
	if config == nil {
		return defaults
	}
	for key := range defaults {
		if val, ok := config[key]; ok {
			defaults[key] = val
		}
	}
	if parentID, ok := config["source_parent_id"].(string); ok {
		defaults["source_parent_id"] = parentID
	}
	if direct, ok := config["direct_to_target"].(bool); ok && direct {
		defaults["direct_to_target"] = true
	}
	return defaults
}
