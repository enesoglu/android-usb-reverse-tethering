"""Camera, cable, light and screens for each moment of the film, from 0 to 1."""
import sys,os,time
sys.path.insert(0,os.path.dirname(os.path.abspath(__file__)))
from scene import *
def track(keys,t):
    """Smooth interpolation (Catmull-Rom with real key times) of tuples."""
    ts=[k[0] for k in keys];V=[np.array(k[1],float) for k in keys]
    if t<=ts[0]:return V[0]
    if t>=ts[-1]:return V[-1]
    i=max(j for j in range(len(ts)-1) if ts[j]<=t)
    def m(j):
        if j in(0,len(ts)-1):return V[0]*0
        a=(V[j]-V[j-1])/(ts[j]-ts[j-1]);b=(V[j+1]-V[j])/(ts[j+1]-ts[j])
        return np.where(a*b>0,2*a*b/(a+b+1e-12),0)
    h=ts[i+1]-ts[i];u=(t-ts[i])/h
    return (2*u**3-3*u*u+1)*V[i]+(u**3-2*u*u+u)*h*m(i)+(-2*u**3+3*u*u)*V[i+1]+(u**3-u*u)*h*m(i+1)
bpy.context.view_layer.update()
PM=phone.matrix_world.copy();PORT=PM@Vector((0,-7.95,.42));PA=phone.rotation_euler.z
LM=lap.matrix_world.copy();LP=LM@Vector((-15.5,5,.72));LA=lap.rotation_euler.z-math.pi/2
plug2.location=LP;plug2.rotation_euler=(0,0,LA)
def axis(a):return Vector((-math.sin(a),math.cos(a),0))
def pose(t,force=None):
    out=PORT-axis(PA)*5.2
    k=track([(.10,(9.5,-14.2,.33,-.95)),(.25,(out.x-1.6,out.y-1.2,.9,-.42)),(.35,(out.x,out.y,.42,PA)),(.375,(*(PORT-axis(PA)*3.4)[:2],.42,PA)),(.45,(*(PORT-axis(PA)*.05)[:2],.42,PA))],t)
    p=Vector(k[:3]);a=float(k[3]);plug.location=p;plug.rotation_euler=(0,0,a)
    back=p-axis(a)*CABLE_OFF;q=back-axis(a)*3.2;q.z=lerp(back.z,.21,.75)
    b2=LP-axis(LA)*CABLE_OFF;c2=b2-axis(LA)*3.5;c2.z=.4
    G=.21
    pts=[p-axis(a)*2.4,back,q]
    pull=ss(.12,.45,t)
    pts+=[(lerp(1.5,8,pull),lerp(-17.0,-18.3,pull),G),(-9,lerp(-15.2,-16.6,pull),G),(-19,-10.2,G),(-28,-11.5,G),(-38,-13,G),(-47,-2,G),(-46,16,G),(-43,32,G)]
    pts+=[c2,b2,LP-axis(LA)*2.4]
    set_cable([tuple(x) for x in pts])
    # screen
    online=t>=.475
    if online:
        n=sum(t>=x for x in(.60,.635,.67,.705));pimg.image=pim[1+n]
    else:pimg.image=pim[0]
    day=ss(.46,.68,t) if force is None else force
    pb.inputs['Emission Strength'].default_value=lerp(1.0,1.5,day) if online else .8
    # light
    bg.inputs[0].default_value=tuple(lerp(a,b,day) for a,b in zip(lin('#2F66C4'),lin('#A9CCFF')));bg.inputs[1].default_value=lerp(.17,.30,day)
    moon.energy=lerp(105000,9000,day);warm.energy=lerp(42000,4000,day);soft.energy=lerp(9000,26000,day)
    sun.energy=lerp(0,4.3,ss(.47,.70,t) if force is None else force);sun.color=tuple(lerp(a,b,day) for a,b in zip(lin('#FF8A3C')[:3],lin('#FFE9CC')[:3]))
    set_sun(math.radians(lerp(163,140,ss(.46,1,t if force is None else .85))),math.radians(lerp(20,43,ss(.46,1,t if force is None else .85))))
    lb.inputs['Emission Strength'].default_value=lerp(.55,1.15,day)
    world_phone=Vector((17,2,.9))
    return p,world_phone
CAM={'wide':dict(res=(1600,900),keys=[
    (0,(2.0,-11,61, 2.0,.6,0, 36, 17,2,.9, 9)),
    (.12,(2.4,-13,58, 2.4,.2,0, 36, 17,2,.9, 9)),
    (.34,(8.5,-29,10.5, 16.0,-8.6,.8, 50, PORT.x,PORT.y,.5, 5)),
    (.455,(11,-26,9, 16.2,-7.6,.8, 50, PORT.x,PORT.y,.5, 4.5)),
    (.66,(3.2,-14,58, 3.2,.6,0, 36, 17,2,.9, 11)),
    (.76,(3.2,-16,56, 3.2,1.0,0, 36, 17,2,.9, 11)),
    (1,(1,-36,22, -4,24,6.5, 34, -10,30,6, 9))]),
 'tall':dict(res=(800,1422),keys=[
    (0,(13.5,-24,76, 13.5,-9.5,0, 36, 17,2,.9, 9)),
    (.12,(13.5,-26,73, 13.5,-9.5,0, 36, 17,2,.9, 9)),
    (.34,(10,-33,15, 16.0,-6.5,.6, 44, PORT.x,PORT.y,.5, 5)),
    (.455,(12,-30,13, 16.2,-6.2,.6, 44, PORT.x,PORT.y,.5, 4.5)),
    (.66,(13.5,-26,72, 13.5,-9.0,0, 36, 17,2,.9, 11)),
    (.76,(13.5,-27,70, 13.5,-8.6,0, 36, 17,2,.9, 11)),
    (1,(8,-61,47, 3.2,17,5, 33, -8,30,5, 9))])}
def camera(kind,t):
    k=track(CAM[kind]['keys'],t);set_cam(k[:3],k[3:6],float(k[6]),k[7:10],float(k[10]))
def render(kind,t,path,scale=1,samples=96,exposure=None):
    pose(t);camera(kind,t);w,h=CAM[kind]['res'];sc.render.resolution_x=int(w*scale);sc.render.resolution_y=int(h*scale);sc.render.resolution_percentage=100
    cy.samples=samples;cy.adaptive_threshold=.02;sc.view_settings.exposure=0 if exposure is None else exposure;sc.render.filepath=path;bpy.ops.render.render(write_still=True)
if __name__=='__main__':
    os.makedirs(os.path.join(HERE,'out'),exist_ok=True)
    kind=sys.argv[1];samples=int(sys.argv[2]);scale=float(sys.argv[3])
    for a in sys.argv[4:]:
        t0=time.time();render(kind,float(a),os.path.join(HERE,'out',f'test-{kind}-{a}.png'),scale,samples);print(kind,a,round(time.time()-t0,1),flush=True)
