<template>
  <div class="pipeline-detail-view">
    <PipelinePanel v-if="pipeline" :pipeline-id="pipelineId" />
    <el-empty v-else description="流水线不存在" :image-size="100">
      <el-button type="primary" @click="$router.push('/')">返回首页</el-button>
    </el-empty>
  </div>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useRoute } from 'vue-router'
import { usePipelineStore } from '@/stores/pipeline'
import PipelinePanel from '@/components/PipelinePanel.vue'

const route = useRoute()
const store = usePipelineStore()

const pipelineId = computed(() => route.params.id as string)
const pipeline = computed(() => store.pipelines[pipelineId.value])
</script>

<style scoped>
.pipeline-detail-view {
  height: 100%;
  overflow-y: auto;
}
</style>
