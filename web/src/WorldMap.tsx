import L from 'leaflet'
import { useEffect, useRef, useState, type RefObject } from 'react'
import type { PointSummary } from './PointCard'
import { siteUrl } from './siteUrl'
import 'leaflet/dist/leaflet.css'

type Block = { x: number; z: number }
type GameBounds = { minX: number; minZ: number; maxX: number; maxZ: number }

export type MapMetadata = {
  version: string
  size: number
  originX: number
  originZ: number
  bounds: GameBounds
  tileSize: number
  minZoom: number
  maxZoom: number
  tileUrl: string
}

const controlBlock: Block = { x: 0, z: 0 }
const controlPosition = blockCenter(controlBlock)
const overviewPadding = 26

function blockCenter({ x, z }: Block) {
  return L.latLng(-(z + 0.5), x + 0.5)
}

function alignMarker(map: L.Map, marker: L.Marker, zoom: number) {
  const center = map.project(marker.getLatLng(), zoom)
  const rounded = center.round()
  const icon = marker.getElement()
  // Leaflet rounds marker positions. Keep the marker centered on the block.
  icon?.style.setProperty('--offset-x', `${center.x - rounded.x}px`)
  icon?.style.setProperty('--offset-y', `${center.y - rounded.y}px`)
}

export function isBlockInBounds({ x, z }: Block, bounds: GameBounds) {
  return x >= bounds.minX && x < bounds.maxX && z >= bounds.minZ && z < bounds.maxZ
}

function blockAt(position: L.LatLng, bounds: GameBounds): Block | null {
  const block = { x: Math.floor(position.lng), z: Math.floor(-position.lat) }
  return isBlockInBounds(block, bounds) ? block : null
}

function viewBounds({ minX, minZ, maxX, maxZ }: GameBounds) {
  return L.latLngBounds([-maxZ, minX], [-minZ, maxX])
}

function mapProjection(metadata: MapMetadata) {
  const scale = 2 ** -metadata.maxZoom
  return {
    ...L.CRS.Simple,
    // Game X is longitude, game Z is negative latitude. Tile (0, 0)
    // starts at the PNG's northwest corner at every native zoom.
    transformation: new L.Transformation(scale, metadata.originX * scale, -scale, metadata.originZ * scale),
  }
}

function blockScale(blocksPerPixel: number) {
  const limit = 76 * blocksPerPixel
  const magnitude = 10 ** Math.floor(Math.log10(limit))
  const steps = [5, 2, 1].find((step) => step * magnitude <= limit) ?? 1
  return steps * magnitude
}

export function WorldMap({
  metadata,
  worldId,
  points,
  selected,
  onSelect,
  onPick,
  panel,
  initialOverview = false,
  onTileResult,
}: {
  metadata: MapMetadata
  worldId: string
  points: PointSummary[]
  selected: PointSummary | null
  onSelect: (point: PointSummary, trigger: HTMLElement | null) => void
  onPick?: (worldId: string, block: Block) => void
  panel?: RefObject<HTMLElement | null>
  initialOverview?: boolean
  onTileResult?: (status: 'loaded' | 'error') => void
}) {
  const canvas = useRef<HTMLDivElement>(null)
  const instance = useRef<L.Map>(null)
  const pointMarkers = useRef(new Map<string, L.Marker>())
  const [hovered, setHovered] = useState<Block | null>(null)
  const [picked, setPicked] = useState<Block | null>(null)
  const [view, setView] = useState({ zoom: metadata.maxZoom, minZoom: metadata.minZoom })
  const maxZoom = metadata.maxZoom + 4
  const hasControlBlock = blockAt(controlPosition, metadata.bounds) !== null
  const bounds = viewBounds(metadata.bounds)

  useEffect(() => {
    const container = canvas.current
    if (!container) return

    const limits = viewBounds(metadata.bounds)
    const map = L.map(container, {
      crs: mapProjection(metadata),
      attributionControl: false,
      zoomControl: false,
      maxZoom,
      maxBounds: limits,
      maxBoundsViscosity: 1,
      trackResize: false,
    })
    instance.current = map

    function updateView() {
      setView({ zoom: map.getZoom(), minZoom: map.getMinZoom() })
    }

    function updateLayout() {
      map.invalidateSize({ animate: false })
      const size = map.getSize()
      const visibleSide = Math.max(1, Math.min(size.x, size.y) - 2 * overviewPadding)
      const zoom = metadata.maxZoom + Math.floor(Math.log2(visibleSide / metadata.size))
      map.setMinZoom(Math.min(zoom, metadata.maxZoom))
    }

    let pointer: L.Point | null = null

    function updateHover() {
      if (!pointer) return
      const block = blockAt(map.containerPointToLatLng(pointer), metadata.bounds)
      setHovered((previous) => previous?.x === block?.x && previous?.z === block?.z ? previous : block)
    }

    function movePointer(event: PointerEvent) {
      if (event.pointerType !== 'mouse') return
      pointer = map.mouseEventToContainerPoint(event)
      updateHover()
    }

    function leaveCanvas() {
      pointer = null
      setHovered(null)
    }

    function pickBlock(event: L.LeafletMouseEvent) {
      const block = blockAt(event.latlng, metadata.bounds)
      if (block) {
        setPicked(block)
        onPick?.(worldId, block)
      }
    }

    updateLayout()
    const demoCenter = L.latLng(-128, -150)
    if (!initialOverview && worldId === 'mp1' && blockAt(demoCenter, metadata.bounds)) {
      map.setView(demoCenter, metadata.maxZoom)
    } else {
      map.fitBounds(limits, { padding: [overviewPadding, overviewPadding], animate: false })
    }
    updateView()

    const tiles = L.tileLayer(siteUrl(metadata.tileUrl), {
      bounds: limits,
      tileSize: metadata.tileSize,
      minZoom: -Infinity,
      maxZoom,
      minNativeZoom: metadata.minZoom,
      maxNativeZoom: metadata.maxZoom,
      noWrap: true,
      keepBuffer: 1,
      updateWhenZooming: false,
    })
    if (onTileResult) {
      tiles.on('load', () => onTileResult('loaded'))
      tiles.on('tileerror', () => onTileResult('error'))
    }
    tiles.addTo(map)

    if (hasControlBlock) {
      const marker = L.marker(controlPosition, {
        icon: L.divIcon({ className: 'control-marker', iconSize: [22, 22] }),
        interactive: false,
        keyboard: false,
      }).addTo(map)

      alignMarker(map, marker, map.getZoom())
      map.on('zoom', () => alignMarker(map, marker, map.getZoom()))
      map.on('zoomanim', (event: L.ZoomAnimEvent) => alignMarker(map, marker, event.zoom))
    }

    const resize = new ResizeObserver(updateLayout)
    resize.observe(container)
    container.addEventListener('pointermove', movePointer)
    container.addEventListener('pointerleave', leaveCanvas)
    map.on('move', updateHover)
    map.on('zoomend zoomlevelschange', updateView)
    map.on('click', pickBlock)

    return () => {
      resize.disconnect()
      container.removeEventListener('pointermove', movePointer)
      container.removeEventListener('pointerleave', leaveCanvas)
      map.off('move', updateHover)
      map.off('zoomend zoomlevelschange', updateView)
      map.off('click', pickBlock)
      map.remove()
      instance.current = null
    }
  }, [hasControlBlock, initialOverview, maxZoom, metadata, onPick, onTileResult, worldId])

  useEffect(() => {
    const map = instance.current
    if (!map) return

    const group = L.layerGroup().addTo(map)
    const markers = pointMarkers.current
    for (const point of points) {
      if (!isBlockInBounds(point, metadata.bounds)) continue
      const marker = L.marker(blockCenter(point), {
        icon: L.divIcon({
          className: `place-marker place-marker--${point.kind}`,
          iconSize: [44, 44],
        }),
      }).addTo(group)
      const icon = marker.getElement()
      const tooltip = document.createElement('span')
      tooltip.textContent = point.name
      marker.bindTooltip(tooltip, { className: 'place-tooltip', direction: 'top', offset: [0, -15] })
      icon?.setAttribute('aria-label', point.name)

      function activate() {
        onSelect(point, icon ?? null)
      }

      icon?.addEventListener('keydown', (event) => {
        if (event.key === 'Enter' || event.key === ' ') {
          event.preventDefault()
          event.stopPropagation()
          activate()
        }
      })
      marker.on('click', activate)
      markers.set(point.id, marker)
    }

    const alignPoints = (zoom: number) => {
      for (const marker of markers.values()) alignMarker(map, marker, zoom)
    }

    const alignOnZoom = () => alignPoints(map.getZoom())
    const alignOnAnimation = (event: L.ZoomAnimEvent) => alignPoints(event.zoom)
    alignOnZoom()
    map.on('zoom', alignOnZoom)
    map.on('zoomanim', alignOnAnimation)
    return () => {
      map.off('zoom', alignOnZoom)
      map.off('zoomanim', alignOnAnimation)
      group.remove()
      markers.clear()
    }
  }, [metadata, points, onSelect])

  useEffect(() => {
    const map = instance.current
    const markers = pointMarkers.current
    for (const [id, marker] of markers) {
      const active = id === selected?.id
      const element = marker.getElement()
      element?.classList.toggle('place-marker--active', active)
      element?.setAttribute('aria-pressed', String(active))
      marker.setZIndexOffset(active ? 1000 : 0)
    }
    const container = canvas.current
    const sidebar = panel?.current
    const marker = selected && markers.get(selected.id)
    if (!map || !container || !marker) return
    setPicked(selected)

    let frame = 0
    const keepPointVisible = () => {
      cancelAnimationFrame(frame)
      frame = requestAnimationFrame(() => {
        const viewport = container.getBoundingClientRect()
        const card = sidebar?.getBoundingClientRect()
        const coveredHeight = card && card.right > viewport.left && card.left < viewport.right
          && card.bottom > viewport.top && card.top < viewport.bottom
          ? viewport.bottom - Math.max(card.top, viewport.top) : 0
        const paddingY = Math.min(26, Math.max(0, Math.floor((viewport.height - coveredHeight - 1) / 2)))
        map.panInside(marker.getLatLng(), {
          paddingTopLeft: [26, paddingY],
          paddingBottomRight: [26, coveredHeight + paddingY],
          animate: false,
        })
      })
    }

    // Resize after the point details load and adjust for the sheet's final position.
    // Dragging and zooming the map do not trigger another pan.
    const resize = new ResizeObserver(keepPointVisible)
    resize.observe(container)
    if (sidebar) resize.observe(sidebar)
    sidebar?.addEventListener('animationend', keepPointVisible)
    keepPointVisible()
    return () => {
      resize.disconnect()
      sidebar?.removeEventListener('animationend', keepPointVisible)
      cancelAnimationFrame(frame)
    }
  }, [metadata, panel, points, selected])

  function showOverview() {
    instance.current?.fitBounds(bounds, { padding: [overviewPadding, overviewPadding], animate: false })
  }

  function showControlBlock() {
    const map = instance.current
    if (!map) return
    map.setView(controlPosition, Math.max(map.getZoom(), metadata.maxZoom + 2), { animate: false })
    setPicked(controlBlock)
    onPick?.(worldId, controlBlock)
  }

  const coordinate = hovered ?? picked
  const blocksPerPixel = 2 ** (metadata.maxZoom - view.zoom)
  const scale = blockScale(blocksPerPixel)

  return (
    <>
      <div className="map-viewport">
        <div className="map-canvas" ref={canvas} aria-label="Интерактивная карта" />
        <div className="map-compass" role="img" aria-label="Север сверху">
          <span aria-hidden="true">С</span>
          <span className="compass-arrow" aria-hidden="true" />
        </div>
        <div className="map-controls" aria-label="Управление картой">
          <div className="control-group">
            <button type="button" title="Увеличить масштаб" aria-label="Увеличить масштаб"
              disabled={view.zoom >= maxZoom} onClick={() => instance.current?.zoomIn()}>+</button>
            <button type="button" title="Уменьшить масштаб" aria-label="Уменьшить масштаб"
              disabled={view.zoom <= view.minZoom} onClick={() => instance.current?.zoomOut()}>−</button>
          </div>
          <div className="control-group">
            {hasControlBlock && (
              <button type="button" title="К контрольному блоку (0, 0)" aria-label="К контрольному блоку (0, 0)"
                onClick={showControlBlock}><span className="control-center" aria-hidden="true" /></button>
            )}
            <button type="button" title="Обзор всей карты" aria-label="Обзор всей карты"
              onClick={showOverview}><span className="control-overview" aria-hidden="true" /></button>
          </div>
        </div>
        <div className="map-scale" aria-label={`Масштаб, ${scale} бл.`}>
          <span>{scale} бл.</span>
          <span className="scale-rule" style={{ width: scale / blocksPerPixel }} />
        </div>
      </div>
      <footer className="map-footer" aria-label="Координаты блока">
        <span className="coordinates-label">Координаты</span>
        <div className="coordinate"><span>X</span><strong>{coordinate?.x ?? '—'}</strong></div>
        <div className="coordinate"><span>Z</span><strong>{coordinate?.z ?? '—'}</strong></div>
        {hasControlBlock && (
          <div className="control-legend" title="Контрольный блок (0, 0)">
            <span aria-hidden="true" />
            Контрольный блок
          </div>
        )}
      </footer>
    </>
  )
}
