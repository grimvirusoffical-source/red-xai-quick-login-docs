import asyncio,base64,json,os,sys,time,uuid
from pathlib import Path
from playwright.async_api import async_playwright
B="http://127.0.0.1:7860"
JS="""async()=>{
 const THREE=await import('three'); const V=await import('/ui/vtuber/viewport.js');
 const {GLTFExporter}=await import('three/addons/exporters/GLTFExporter.js');
 const cv=document.createElement('canvas'); cv.width=640; cv.height=360; document.body.appendChild(cv);
 const r=new THREE.WebGLRenderer({canvas:cv,antialias:true,preserveDrawingBuffer:true}); r.setSize(640,360,false);
 const sc=new THREE.Scene(); const g=V.buildBackground(sc,r,'emo_bedroom',null);
 V.animateBackground(g,1.0);
 const cam=new THREE.PerspectiveCamera(50,16/9,0.05,200); cam.position.set(0,1.5,4.5); cam.lookAt(0,1.3,-3);
 r.render(sc,cam); const thumb=cv.toDataURL('image/png');
 const ab=await new GLTFExporter().parseAsync(g,{binary:true});
 let s='';const u=new Uint8Array(ab);for(let i=0;i<u.length;i+=32768)s+=String.fromCharCode.apply(null,u.subarray(i,i+32768));
 let n=0; g.traverse(o=>{if(o.isMesh)n++;});
 return {glb:btoa(s),thumb,meshes:n,bg:g.userData.bg};}"""
async def main():
    async with async_playwright() as p:
        b=await p.chromium.launch(args=["--use-angle=metal","--enable-unsafe-swiftshader"])
        pg=await b.new_page()
        await pg.goto(B+"/ui/stage.html?obs=1&export=1"); await pg.wait_for_timeout(1500)
        r=await pg.evaluate(JS); await b.close()
    data=Path.home()/"LumiAI/data"
    sys.path.insert(0,"/Applications/LumiAI.app/Contents/Resources/backend")
    from toxicai.vtuber.library import Library
    bgr=None
    for c in data.rglob("backgrounds"):
        if c.is_dir() and c.parent.name=="vtuber": bgr=c;break
    bgr=bgr or data/"vtuber/backgrounds"
    bid=uuid.uuid4().hex[:12]; d=bgr/bid; d.mkdir(parents=True)
    (d/"scene.glb").write_bytes(base64.b64decode(r["glb"]))
    (d/"thumb.png").write_bytes(base64.b64decode(r["thumb"].split(",")[1]))
    m={"id":bid,"name":"Emo bedroom (TV glow)","prompt":"procedural: emo bedroom lit only by a TV, stylized band-name posters (no logos)","file":"scene.glb","thumb":"thumb.png","task_id":None,"procedural":"emo_bedroom","created":time.time()}
    (d/"meta.json").write_text(json.dumps(m,indent=2))
    print(json.dumps({"bid":bid,"dir":str(d),"glb_bytes":(d/"scene.glb").stat().st_size,"meshes":r["meshes"]}))
asyncio.run(main())
