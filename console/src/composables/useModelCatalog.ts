import type { ModelCatalog } from '../types.ts'
import { shallowRef } from "vue";
import { request } from "../api/http.ts";

// Share saved configuration so every chat shows the current default immediately.
export const modelCatalog = shallowRef<ModelCatalog | null>(null);
let loading: Promise<ModelCatalog> | null;
export function loadModelCatalog() {
  if (!loading)
    loading = request<ModelCatalog>("/api/v1/models")
      .then((value) => {
        modelCatalog.value = value;
        return value;
      })
      .finally(() => {
        loading = null;
      });
  return loading;
}
