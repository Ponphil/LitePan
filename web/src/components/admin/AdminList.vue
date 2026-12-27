<script setup lang="ts">
import { computed, type ComponentPublicInstance } from "vue";
import type { AdminListColumn } from "./adminList";

type AnyRow = any;

const props = withDefaults(
  defineProps<{
    columns: AdminListColumn[];
    rows?: AnyRow[];
    rowKey?: string | ((row: AnyRow, index: number) => string | number);
    rowClass?: string | ((row: AnyRow, index: number) => string);
    rowDetail?: (row: AnyRow, index: number) => boolean;
    rowAttrs?: (row: AnyRow, index: number) => Record<string, string | number | boolean | undefined>;
    bodyRef?: (el: HTMLElement | null) => void;
    loading?: boolean;
    loadingText?: string;
    emptyText?: string;
    minWidth?: string;
    mobileMinWidth?: string;
  }>(),
  {
    rows: () => [],
    rowKey: "id",
    rowClass: "",
    loading: false,
    loadingText: "加载中...",
    emptyText: "暂无数据",
    minWidth: "",
    mobileMinWidth: "",
  },
);

function getCellValue(row: AnyRow, key: string): unknown {
  if (row !== null && typeof row === "object" && key in row) {
    return row[key];
  }
  return "";
}

function rowKeyOf(row: AnyRow, index: number): string | number {
  return typeof props.rowKey === "function" ? props.rowKey(row, index) : row[props.rowKey];
}

function rowClassOf(row: AnyRow, index: number): string {
  return typeof props.rowClass === "function" ? props.rowClass(row, index) : props.rowClass;
}

function columnStyle(column: AdminListColumn): Record<string, string> {
  const style: Record<string, string> = {};
  if (column.width) style["--admin-list-col-width"] = column.width;
  if (column.mobileWidth) style["--admin-list-col-mobile-width"] = column.mobileWidth;
  if (column.minWidth) style["--admin-list-col-min-width"] = column.minWidth;
  if (column.mobileMinWidth) style["--admin-list-col-mobile-min-width"] = column.mobileMinWidth;
  return style;
}

const tableStyle = computed<Record<string, string>>(() => {
  const style: Record<string, string> = {};
  if (props.minWidth) style["--admin-list-min-width"] = props.minWidth;
  if (props.mobileMinWidth) style["--admin-list-mobile-min-width"] = props.mobileMinWidth;
  return style;
});

function setBodyElement(el: Element | ComponentPublicInstance | null) {
  props.bodyRef?.(el instanceof HTMLElement ? el : null);
}
</script>

<template>
  <div class="admin-list">
    <table class="admin-list__table" :aria-busy="loading ? 'true' : undefined" :style="tableStyle">
      <thead>
        <tr class="admin-list__head-row">
          <th
            v-for="column in columns"
            :key="column.key"
            scope="col"
            class="admin-list__th"
            :class="[
              column.align ? `admin-list__cell--align-${column.align}` : '',
              column.hideOnMobile ? 'admin-list__cell--hide-mobile' : '',
              column.headerClass,
            ]"
            :style="columnStyle(column)"
          >
            <slot :name="`head-${column.key}`" :column="column">{{ column.label }}</slot>
          </th>
        </tr>
      </thead>
      <tbody :ref="setBodyElement">
        <tr v-if="loading">
          <td class="admin-list__state-cell" :colspan="columns.length">{{ loadingText }}</td>
        </tr>
        <tr v-else-if="!rows.length">
          <td class="admin-list__state-cell" :colspan="columns.length">{{ emptyText }}</td>
        </tr>
        <template v-else>
          <template v-for="(row, index) in rows" :key="rowKeyOf(row, index)">
            <tr
              class="admin-list__row"
              :class="[rowClassOf(row, index), rowDetail && rowDetail(row, index) ? 'admin-list__row--has-detail' : '']"
              v-bind="rowAttrs ? rowAttrs(row, index) : {}"
            >
              <td
                v-for="column in columns"
                :key="column.key"
                class="admin-list__td"
                :class="[
                  column.align ? `admin-list__cell--align-${column.align}` : '',
                  column.hideOnMobile ? 'admin-list__cell--hide-mobile' : '',
                  column.truncate ? 'admin-list__cell--truncate' : '',
                  column.cellClass,
                ]"
                :style="columnStyle(column)"
              >
                <slot :name="`cell-${column.key}`" :row="row" :index="index" :value="getCellValue(row, column.key)">
                  {{ getCellValue(row, column.key) }}
                </slot>
              </td>
            </tr>
            <tr v-if="rowDetail && rowDetail(row, index)" class="admin-list__detail-row">
              <td class="admin-list__detail-cell" :colspan="columns.length">
                <slot name="row-detail" :row="row" :index="index" />
              </td>
            </tr>
          </template>
        </template>
      </tbody>
    </table>
  </div>
</template>

<style scoped>
.admin-list { min-width: 0; }

.admin-list__table {
  width: 100%;
  border-collapse: collapse;
  table-layout: fixed;
  font-size: 12.5px;
  min-width: var(--admin-list-min-width, 0);
}

.admin-list__th,
.admin-list__td {
  box-sizing: border-box;
  width: var(--admin-list-col-width, auto);
  min-width: var(--admin-list-col-min-width, 0);
}

/* 列名与正文同字号，不再加分隔线。 */
.admin-list__th {
  padding: 12px 18px 7px;
  border: 0;
  background: transparent;
  color: var(--text-muted);
  font-size: 12.5px;
  font-weight: 600;
  letter-spacing: 0;
  line-height: 1.35;
  text-align: left;
  white-space: nowrap;
}

.admin-list__td {
  padding: 16px 18px;
  border-bottom: 1px solid var(--border-soft);
  color: var(--text-regular);
  line-height: 1.5;
  text-align: left;
  vertical-align: middle;
}

.admin-list__th:first-child,
.admin-list__td:first-child { padding-left: 24px; }
.admin-list__th:last-child,
.admin-list__td:last-child { padding-right: 24px; }

.admin-list__row {
  position: relative;
  transition: background-color .15s ease;
}

.admin-list__row:hover {
  z-index: 2;
  background: color-mix(in srgb, var(--brand) 3.5%, transparent);
}

.admin-list__row--has-detail > .admin-list__td { border-bottom: 0; }

.admin-list__detail-cell {
  padding: 0 24px 14px;
  border-bottom: 1px solid var(--border-soft);
  background: color-mix(in srgb, var(--brand) 4%, var(--surface));
}

.admin-list__detail-row:last-child > .admin-list__detail-cell {
  border-bottom: 0;
  border-radius: 0 0 var(--radius-md) var(--radius-md);
}

.admin-list__table tbody tr:last-child > .admin-list__td { border-bottom: 0; }

.admin-list__cell--align-center { text-align: center; }
.admin-list__cell--align-right { text-align: right; }

.admin-list__cell--truncate {
  max-width: 0;
  overflow: hidden;
}

.admin-list__state-cell {
  padding: 32px 18px;
  color: var(--text-muted);
  text-align: center;
}

@media (max-width: 768px) {
  .admin-list__table { min-width: var(--admin-list-mobile-min-width, var(--admin-list-min-width, 0)); }

  .admin-list__th,
  .admin-list__td {
    width: var(--admin-list-col-mobile-width, var(--admin-list-col-width, auto));
    min-width: var(--admin-list-col-mobile-min-width, var(--admin-list-col-min-width, 0));
    padding: 10px 8px;
  }

  .admin-list__th { padding-top: 9px; padding-bottom: 5px; }

  .admin-list__th:first-child,
  .admin-list__td:first-child { padding-left: 14px; }

  .admin-list__th:last-child,
  .admin-list__td:last-child { padding-right: 14px; }

  .admin-list__detail-cell {
    padding: 0 14px 12px;
  }

  .admin-list__cell--hide-mobile { display: none !important; }
}
</style>
