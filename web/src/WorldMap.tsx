import L from 'leaflet'
import { useEffect, useRef, useState } from 'react'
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
const controlPosition = L.latLng(-(controlBlock.z + 0.5), controlBlock.x + 0.5)
const overviewPadding = 26

function blockAt(position: L.LatLng, bounds: GameBounds): Block | null {
  const x = Math.floor(position.lng)
  const z = Math.floor(-position.lat)
  if (x < bounds.minX || x >= bounds.maxX || z < bounds.minZ || z >= bounds.maxZ) {
    return null
  }
  return { x, z }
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

export function WorldMap({ metadata, worldId }: { metadata: MapMetadata; worldId: string }) {
  const canvas = useRef<HTMLDivElement>(null)
  const instance = useRef<L.Map>(null)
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
      if (block) setPicked(block)
    }

    updateLayout()
    const demoCenter = L.latLng(-128, -150)
    if (worldId === 'mp1' && blockAt(demoCenter, metadata.bounds)) {
      map.setView(demoCenter, metadata.maxZoom)
    } else {
      map.fitBounds(limits, { padding: [overviewPadding, overviewPadding], animate: false })
    }
    updateView()

    L.tileLayer(metadata.tileUrl, {
      bounds: limits,
      tileSize: metadata.tileSize,
      minZoom: -Infinity,
      maxZoom,
      minNativeZoom: metadata.minZoom,
      maxNativeZoom: metadata.maxZoom,
      noWrap: true,
      keepBuffer: 1,
      updateWhenZooming: false,
    }).addTo(map)

    if (hasControlBlock) {
      const marker = L.marker(controlPosition, {
        icon: L.divIcon({ className: 'control-marker', iconSize: [22, 22] }),
        interactive: false,
        keyboard: false,
      }).addTo(map)

      function alignMarker(zoom: number) {
        const center = map.project(controlPosition, zoom)
        const rounded = center.round()
        const icon = marker.getElement()
        // Leaflet positions marker icons on whole pixels. Retain the block's
        // half-pixel center at 1:1 and its subpixel position at overview levels.
        icon?.style.setProperty('--offset-x', `${center.x - rounded.x}px`)
        icon?.style.setProperty('--offset-y', `${center.y - rounded.y}px`)
      }

      alignMarker(map.getZoom())
      map.on('zoom', () => alignMarker(map.getZoom()))
      map.on('zoomanim', (event: L.ZoomAnimEvent) => alignMarker(event.zoom))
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
  }, [hasControlBlock, maxZoom, metadata, worldId])

  function showOverview() {
    instance.current?.fitBounds(bounds, { padding: [overviewPadding, overviewPadding], animate: false })
  }

  function showControlBlock() {
    const map = instance.current
    if (!map) return
    map.setView(controlPosition, Math.max(map.getZoom(), metadata.maxZoom + 2), { animate: false })
    setPicked(controlBlock)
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
