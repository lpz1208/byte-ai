import { createRouter, createWebHistory } from 'vue-router'

const router = createRouter({
  history: createWebHistory(),
  routes: [
    {
      path: '/',
      name: 'home',
      component: () => import('@/views/HomeView.vue')
    },
    {
      path: '/pipeline/:id',
      name: 'pipeline-detail',
      component: () => import('@/views/PipelineDetailView.vue')
    }
  ]
})

export default router
