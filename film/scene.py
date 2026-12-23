import bpy,math,sys,os,random
import numpy as np
from mathutils import Vector,Matrix
HERE=os.path.dirname(os.path.abspath(__file__))
TAU=math.tau
def ss(a,b,x):
    t=min(1,max(0,(x-a)/(b-a)));return t*t*(3-2*t)
def lerp(a,b,t):return a+(b-a)*t
def lin(h):
    c=[int(h[i:i+2],16)/255 for i in(1,3,5)];return tuple((x/12.92 if x<=.04045 else((x+.055)/1.055)**2.4) for x in c)+(1,)
bpy.ops.wm.read_factory_settings(use_empty=True)
sc=bpy.context.scene
def link(o):sc.collection.objects.link(o);return o
def mat(name,color,rough=.5,metal=0,**kw):
    m=bpy.data.materials.new(name);m.use_nodes=True;b=m.node_tree.nodes['Principled BSDF']
    b.inputs['Base Color'].default_value=lin(color);b.inputs['Roughness'].default_value=rough;b.inputs['Metallic'].default_value=metal
    for k,v in kw.items():b.inputs[k.replace('_',' ')].default_value=v
    return m
def noise_bump(m,scale,strength,dist=.02,detail=6,rough=None):
    t=m.node_tree;b=t.nodes['Principled BSDF'];n=t.nodes.new('ShaderNodeTexNoise');n.inputs['Scale'].default_value=scale;n.inputs['Detail'].default_value=detail
    c=t.nodes.new('ShaderNodeTexCoord');t.links.new(c.outputs['Object'],n.inputs['Vector'])
    u=t.nodes.new('ShaderNodeBump');u.inputs['Strength'].default_value=strength;u.inputs['Distance'].default_value=dist
    t.links.new(n.outputs['Fac'],u.inputs['Height']);t.links.new(u.outputs['Normal'],b.inputs['Normal'])
    if rough:
        r=t.nodes.new('ShaderNodeMapRange');r.inputs['To Min'].default_value=rough[0];r.inputs['To Max'].default_value=rough[1];t.links.new(n.outputs['Fac'],r.inputs['Value']);t.links.new(r.outputs['Result'],b.inputs['Roughness'])
    return m
def mesh(name,v,f,m,smooth=True):
    me=bpy.data.meshes.new(name);me.from_pydata(v,[],f);me.update();o=link(bpy.data.objects.new(name,me));me.materials.append(m)
    if smooth:me.shade_smooth()
    return o
def outline(w,h,r,n=10):
    p=[];r=min(r,w/2-1e-4,h/2-1e-4)
    for cx,cy,a0 in((w/2-r,h/2-r,0),(-w/2+r,h/2-r,90),(-w/2+r,-h/2+r,180),(w/2-r,-h/2+r,270)):
        for i in range(n+1):
            a=math.radians(a0+90*i/n);p.append((cx+r*math.cos(a),cy+r*math.sin(a)))
    return p
def slab(name,w,h,t,r,e,m,n=10,k=6):
    """Rounded slab, thickness t along z from 0, edge rounding e."""
    v=[];f=[];rings=[]
    prof=[(e*(1-math.sin(a)),e*(1-math.cos(a))) for a in[math.pi/2*i/k for i in range(k+1)]]
    lv=[(i,z) for i,z in prof]+[(i,t-z) for i,z in reversed(prof)]
    for inset,z in lv:
        rings.append(len(v));v+=[(x,y,z) for x,y in outline(w-2*inset,h-2*inset,max(r-inset,.001),n)]
    c=4*(n+1)
    for a,b in zip(rings,rings[1:]):f+=[(a+i,a+(i+1)%c,b+(i+1)%c,b+i) for i in range(c)]
    f.append(tuple(range(c))[::-1]);f.append(tuple(rings[-1]+i for i in range(c)))
    o=mesh(name,v,f,m);mod=o.modifiers.new('e','WEIGHTED_NORMAL');mod.keep_sharp=True;return o
def lathe(name,pts,m,n=96):
    v=[(r*math.cos(TAU*i/n),r*math.sin(TAU*i/n),z) for r,z in pts for i in range(n)]
    f=[(j*n+i,j*n+(i+1)%n,(j+1)*n+(i+1)%n,(j+1)*n+i) for j in range(len(pts)-1) for i in range(n)]
    return mesh(name,v,f,m)
def empty(name,loc=(0,0,0),rot=0):
    o=link(bpy.data.objects.new(name,None));o.location=loc;o.rotation_euler=(0,0,rot);return o
def put(o,p,loc=(0,0,0),rot=(0,0,0)):o.parent=p;o.location=loc;o.rotation_euler=rot;return o
def screen(name,w,h,r,imgs,strength):
    v=[(x,y,0) for x,y in outline(w,h,r,10)];o=mesh(name,v,[tuple(range(len(v)))],None or bpy.data.materials.new(name),False)
    uv=o.data.uv_layers.new();
    for l in o.data.loops:
        x,y,_=v[l.vertex_index];uv.data[l.index].uv=(x/w+.5,y/h+.5)
    m=o.data.materials[0];m.use_nodes=True;t=m.node_tree;b=t.nodes['Principled BSDF'];i=t.nodes.new('ShaderNodeTexImage')
    b.inputs['Base Color'].default_value=(.004,.004,.005,1);b.inputs['Roughness'].default_value=.07;b.inputs['Specular IOR Level'].default_value=.35
    t.links.new(i.outputs['Color'],b.inputs['Emission Color']);b.inputs['Emission Strength'].default_value=strength
    loaded=[bpy.data.images.load(os.path.join(HERE,'tex',x)) for x in imgs];i.image=loaded[0]
    return o,i,b,loaded

# ---------- set ----------
paint=noise_bump(mat('paint','#0E5FB4',.6),1.1,.05,.02,5,(.78,.88));paint.node_tree.nodes['Principled BSDF'].inputs['Specular IOR Level'].default_value=.06
cyc=[(-300,0),(66,0)]+[(66+16*math.sin(math.pi/2*i/16),16-16*math.cos(math.pi/2*i/16)) for i in range(1,17)]+[(82,60)]
desk=mesh('desk',[(x,y,z) for y,z in cyc for x in(-500,500)],[(2*i,2*i+1,2*i+3,2*i+2) for i in range(len(cyc)-1)],paint)
black=mat('black','#050506',.25);alu=noise_bump(mat('alu','#C9D6E4',.34,1),90,.05,.004)
ceramic=mat('ceramic','#F3F0E8',.22,0,Coat_Weight=.6);coffee=mat('coffee','#1b0d06',.06)
rubber=noise_bump(mat('rubber','#FF5A00',.48),55,.10,.004)
steel=mat('steel','#D9D9DB',.2,1);keym=noise_bump(mat('key','#1B2430',.55),40,.05,.004)

# phone (port end is -y)
phone=empty('phone',(17,2,0),math.radians(-7))
body=put(slab('body',7.5,15.9,.84,1.15,.17,alu,14),phone)
def cut(o,cutters):
    for c in cutters:
        m=o.modifiers.new('c','BOOLEAN');m.object=c;m.solver='EXACT';c.hide_render=True;c.parent=phone
        o.modifiers.move(len(o.modifiers)-1,0)
def bore(w,t,x,depth):
    c=slab('bore',w,t,depth*2,t/2-.002,.001,black,8,2);c.location=(x,-7.95,.42);c.rotation_euler=(math.radians(90),0,0);c.location.y+=depth;return c
cut(body,[bore(.92,.34,0,.75)]+[bore(.13,.13,s*(1.5+.27*i),.25) for s in(-1,1) for i in range(5)])
tongue=put(slab('tongue',.62,.07,.55,.03,.01,black,4,2),phone,(0,-7.15,.42),(math.radians(90),0,0))
glass=put(slab('glass',7.3,15.7,.03,1.06,.02,black,14,3),phone,(0,0,.83))
P_IMG=['off.png','on0.png','on1.png','on2.png','on3.png','on4.png']
ps,pimg,pb,pim=screen('pscreen',7.04,15.44,.95,P_IMG,1);put(ps,phone,(0,0,.8615))
put(slab('btn',.12,1.6,.3,.06,.05,alu,6,3),phone,(3.76,2.2,.27))

# laptop
lap=empty('laptop',(-13,35.5,0),math.radians(3))
W,D=31,21.5
base=put(slab('base',W,D,1.15,1.0,.22,alu,12),lap,(0,0,.15))
put(slab('well',27.4,10.2,.02,.35,.005,keym,8,2),lap,(0,3.6,1.297))
rows=[14,14,13,12]
for r,n in enumerate([15,14,14,13,12]):
    total=27.0;kw=total/n
    for i in range(n):
        put(slab('k',kw-.24,1.62,.12,.16,.05,keym,4,3),lap,(-total/2+kw*(i+.5),7.7-r*1.9,1.31))
for x,w in((-10.9,4.9),(0,13),(9.2,4.9)):
    put(slab('k',w,1.62,.12,.16,.05,keym,4,3),lap,(x,-1.8,1.31))
put(slab('pad',11,6.0,.012,.35,.004,mat('pad','#B4C3D4',.28,1),8,2),lap,(0,-6.2,1.297))
lid=empty('lid');put(lid,lap,(0,D/2-.35,1.25),(math.radians(108),0,0))
put(slab('lidb',W,20.6,.5,1.0,.16,alu,12),lid,(0,10.3,-.5))
put(slab('lidg',W-.5,20.1,.02,.85,.01,black,12,2),lid,(0,10.3,0))
ls,limg,lb,lim=screen('lscreen',29.6,18.9,.4,['laptop.png'],1);put(ls,lid,(0,10.45,.022))

# mug
mug=empty('mug',(35.5,17,0),.5)
prof=[(0,0),(3.5,0),(3.75,.08),(3.95,.35),(4.05,1),(4.05,8.7),(4.0,8.88),(3.87,8.95),(3.74,8.88),(3.7,8.7),(3.7,1.2),(3.3,.75),(0,.7)]
put(lathe('mugb',prof,ceramic),mug);put(lathe('cof',[(0,7.3),(3.71,7.3)],coffee),mug)
cu=bpy.data.curves.new('h','CURVE');cu.dimensions='3D';cu.bevel_depth=.5;cu.bevel_resolution=8;sp=cu.splines.new('NURBS');hp=[(3.6,0,7.4),(5.0,0,7.6),(6.7,0,6.9),(6.9,0,4.8),(6.3,0,2.8),(4.8,0,2.0),(3.6,0,2.1)]
sp.points.add(len(hp)-1)
for p,q in zip(sp.points,hp):p.co=(*q,1)
sp.use_endpoint_u=True;sp.order_u=4;sp.resolution_u=16;cu.materials.append(ceramic);ho=link(bpy.data.objects.new('h',cu));put(ho,mug)

# plugs: tip points to +y, origin at the shoulder where metal meets the housing
def make_plug(name):
    p=empty(name)
    shell=slab('shell',.84,.26,.67,.128,.03,steel,10,3);put(shell,p,(0,.0,0),(math.radians(-90),0,0))
    hole=slab('hole',.70,.13,.02,.06,.002,black,8,2);put(hole,p,(0,.662,0),(math.radians(-90),0,0))
    h=slab('house',1.2,.62,2.3,.27,.12,rubber,12,6);put(h,p,(0,-2.3,0),(math.radians(-90),0,0))
    pts=[(.0,0),(.30,0)]
    z=0
    for i in range(6):
        r=.33-.014*i;pts+=[(r,z+.02),(r,z+.13),(r-.05,z+.15),(r-.05,z+.2)];z+=.21
    pts+=[(.0,z)]
    b=lathe('boot',pts,rubber,48);put(b,p,(0,-2.28,0),(math.radians(90),0,0))
    return p
plug=make_plug('plug');plug2=make_plug('plug2')
CABLE_OFF=3.3

# braided cable, rebuilt for every frame
braid=mat('braid','#FF5A00',.72,0,Sheen_Weight=.12,Sheen_Roughness=.5,Specular_IOR_Level=.2)
tb=braid.node_tree;at=tb.nodes.new('ShaderNodeAttribute');at.attribute_name='h';mr=tb.nodes.new('ShaderNodeValToRGB')
mr.color_ramp.elements[0].color=lin('#8F2A00');mr.color_ramp.elements[1].color=lin('#FF6410');mr.color_ramp.elements[1].position=.75
tb.links.new(at.outputs['Fac'],mr.inputs['Fac']);tb.links.new(mr.outputs['Color'],tb.nodes['Principled BSDF'].inputs['Base Color'])
SEG=120;STEP=.045;LEN=170;RAD=.205
NR=int(LEN/STEP);uu=np.arange(NR)*STEP;vv=np.arange(SEG)/SEG
U,V=np.meshgrid(uu,vv,indexing='ij');N=8
A=N*V+U*1.55;B=N*V-U*1.55;fa=A%1;fb=B%1
pa=np.sqrt(np.clip(1-(2*fa-1)**2,0,1));pb_=np.sqrt(np.clip(1-(2*fb-1)**2,0,1))
over=((np.floor(A)+np.floor(B))%2)==0
H=np.where(over,pa*(.55+.45*np.sin(np.pi*fb))+.10*np.cos(TAU*4*fa),pb_*(.55+.45*np.sin(np.pi*fa))+.10*np.cos(TAU*4*fb))
H=np.clip(H,0,1.1)
cme=bpy.data.meshes.new('cable');idx=np.arange(NR*SEG).reshape(NR,SEG);nx=np.roll(idx,-1,1)
faces=np.stack([idx[:-1],nx[:-1],nx[1:],idx[1:]],-1).reshape(-1,4)
cme.vertices.add(NR*SEG);cme.loops.add(faces.size);cme.polygons.add(len(faces))
cme.loops.foreach_set('vertex_index',faces.ravel().astype(np.int32));cme.polygons.foreach_set('loop_start',(np.arange(len(faces))*4).astype(np.int32))
cme.update(calc_edges=True);cme.shade_smooth();cme.materials.append(braid)
ha=cme.attributes.new('h','FLOAT','POINT');ha.data.foreach_set('value',H.ravel().astype(np.float32))
link(bpy.data.objects.new('cable',cme))
def spline(P,per=60):
    P=np.array(P,float);Q=np.vstack([2*P[0]-P[1],P,2*P[-1]-P[-2]]);out=[]
    for i in range(1,len(Q)-2):
        p0,p1,p2,p3=Q[i-1:i+3];d=[max(np.linalg.norm(b-a)**.5,1e-4) for a,b in((p0,p1),(p1,p2),(p2,p3))]
        t0=0;t1=d[0];t2=t1+d[1];t3=t2+d[2];t=np.linspace(t1,t2,per,endpoint=False)[:,None]
        a1=(t1-t)/(t1-t0)*p0+(t-t0)/(t1-t0)*p1;a2=(t2-t)/(t2-t1)*p1+(t-t1)/(t2-t1)*p2;a3=(t3-t)/(t3-t2)*p2+(t-t2)/(t3-t2)*p3
        b1=(t2-t)/(t2-t0)*a1+(t-t0)/(t2-t0)*a2;b2=(t3-t)/(t3-t1)*a2+(t-t1)/(t3-t1)*a3
        out.append((t2-t)/(t2-t1)*b1+(t-t1)/(t2-t1)*b2)
    return np.vstack(out+[P[-1:]])
def set_cable(P):
    C=spline(P);s=np.concatenate([[0],np.cumsum(np.linalg.norm(np.diff(C,axis=0),axis=1))]);L=s[-1]
    q=np.minimum(uu,L);X=np.stack([np.interp(q,s,C[:,k]) for k in range(3)],1)
    k=np.exp(-.5*(np.arange(-18,19)/7)**2);k/=k.sum()
    T=np.gradient(X,axis=0);T=np.stack([np.convolve(np.pad(T[:,j],18,'edge'),k,'valid') for j in range(3)],1);T/=np.linalg.norm(T,axis=1,keepdims=True)+1e-9
    up=np.array([0,0,1.]);S=np.cross(T,up);S/=np.linalg.norm(S,axis=1,keepdims=True)+1e-9;O=np.cross(S,T)
    r=(RAD-.035+.045*H);r[uu>L]=0
    a=TAU*V;vt=X[:,None,:]+(np.cos(a)*r)[...,None]*S[:,None,:]+(np.sin(a)*r)[...,None]*O[:,None,:]
    cme.vertices.foreach_set('co',vt.ravel().astype(np.float32));cme.update()

# ---------- light ----------
w=bpy.data.worlds.new('w');sc.world=w;w.use_nodes=True;bg=w.node_tree.nodes['Background']
def area(name,loc,target,size,color):
    l=bpy.data.lights.new(name,'AREA');l.size=size;l.color=lin(color)[:3];o=link(bpy.data.objects.new(name,l));o.location=loc
    o.rotation_euler=(Vector(target)-Vector(loc)).to_track_quat('-Z','Y').to_euler();return l
moon=area('moon',(-90,55,120),(0,0,0),60,'#8DB8FF');soft=area('soft',(80,-60,140),(0,5,0),120,'#CFE4FF')
warm=area('warm',(-60,30,90),(5,-10,0),50,'#FFD9B8');wc=bpy.data.collections.new('cableset')
for o in list(sc.objects):
    if o.name=='cable' or (o.parent and o.parent.name in('plug','plug2')):wc.objects.link(o)
warmo=bpy.data.objects['warm'];warmo.light_linking.receiver_collection=wc
sun=bpy.data.lights.new('sun','SUN');suno=link(bpy.data.objects.new('sun',sun));sun.angle=math.radians(1.3)
# window frame and a plant outside the frame, only seen as shadows
shade=mat('shade','#224466',.9);gobo=empty('gobo')
def bar(x,y,wd,h):
    o=mesh('bar',[(x-wd/2,y-h/2,0),(x+wd/2,y-h/2,0),(x+wd/2,y+h/2,0),(x-wd/2,y+h/2,0)],[(0,1,2,3)],shade,False);o.parent=gobo;o.visible_camera=False;o.visible_glossy=False;o.visible_diffuse=False
for x,wd in((-215,170),(-42,4.2),(42,4.2),(215,170)):bar(x,0,wd,400)
for y,h in((-190,190),(0,4.2),(190,190)):bar(0,y,400,h)
random.seed(11);plant=empty('plant',(-34,30,0));plant.parent=gobo
def leaf(x,y,L,a,z):
    p=[];n=14
    for i in range(n+1):
        t=i/n;p.append((t*L,.21*L*math.sin(math.pi*t**.8)))
    p+=[(q[0],-q[1]) for q in reversed(p[1:-1])];c,s=math.cos(a),math.sin(a)
    o=mesh('leaf',[(x+c*u-s*v,y+s*u+c*v,z) for u,v in p],[tuple(range(len(p)))],shade,False);o.parent=plant;o.visible_camera=False;o.visible_glossy=False;o.visible_diffuse=False
for bx,by,ang,cnt in((74,44,3.62,12),(80,20,3.25,11),(56,66,4.05,11)):
    for i in range(cnt):
        t=8+i*4.6;a=ang+.012*t;x=bx+math.cos(a)*t;y=by+math.sin(a)*t
        leaf(x,y,13-.5*i,a+(.85 if i%2 else -.85)+random.uniform(-.2,.2),-72+random.uniform(-6,6))
for o in plant.children:o.hide_render=True
def set_sun(az,el,shift=(0,0)):
    d=Vector((math.cos(az)*math.cos(el),math.sin(az)*math.cos(el),math.sin(el)));suno.rotation_euler=d.to_track_quat('Z','Y').to_euler()
    gobo.location=Vector((6+shift[0],4+shift[1],0))+d*150;gobo.rotation_euler=d.to_track_quat('Z','Y').to_euler()

cam=bpy.data.cameras.new('cam');camo=link(bpy.data.objects.new('cam',cam));sc.camera=camo;cam.sensor_width=36;cam.clip_end=2000;cam.dof.use_dof=True
def set_cam(pos,look,lens,focus,fstop,up=Vector((0,0,1))):
    pos,look=Vector(pos),Vector(look);z=(pos-look).normalized();x=up.cross(z).normalized();y=z.cross(x)
    camo.matrix_world=Matrix((( x.x,y.x,z.x,pos.x),(x.y,y.y,z.y,pos.y),(x.z,y.z,z.z,pos.z),(0,0,0,1)))
    cam.lens=lens;cam.dof.focus_distance=(Vector(focus)-pos).length;cam.dof.aperture_fstop=fstop

# ---------- render settings ----------
sc.render.engine='CYCLES';cy=sc.cycles
pr=bpy.context.preferences.addons['cycles'].preferences
pr.compute_device_type='OPTIX';pr.get_devices()
for d in pr.devices:d.use=d.type=='OPTIX'
cy.device='GPU';cy.use_denoising=True;cy.denoiser='OPENIMAGEDENOISE';cy.denoising_use_gpu=True
cy.max_bounces=6;cy.diffuse_bounces=3;cy.glossy_bounces=3;cy.caustics_reflective=False;cy.caustics_refractive=False;cy.sample_clamp_indirect=4
sc.render.use_persistent_data=False
sc.view_settings.view_transform='AgX';sc.view_settings.look='AgX - Medium High Contrast'
sc.render.image_settings.file_format='PNG'
