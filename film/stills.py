"""Render the two cable close-ups."""
from film import *
os.makedirs(os.path.join(HERE,"out"),exist_ok=True)
def still(name,t,cam,res,day=None,samples=160,scale=1):
    pose(t,day);set_cam(*cam[:2],cam[2],cam[3],cam[4]);sc.render.resolution_x=int(res[0]*scale);sc.render.resolution_y=int(res[1]*scale)
    cy.samples=samples;cy.adaptive_threshold=.015;sc.render.filepath=os.path.join(HERE,'out',name+'.png');bpy.ops.render.render(write_still=True);print(name,flush=True)
if __name__=='__main__':
    sc_=float(sys.argv[1]);n=int(sys.argv[2])
    still('weave',.72,((-6,-23.5,4.2),(-13.5,-13.2,.2),70,(-11.5,-15.6,.4),3.2),(2400,1200),None,n,sc_)
    still('loose',0,((13,-23,7),(6.5,-13.5,0),58,(9.3,-13.9,.5),4),(2400,1200),1,n,sc_)
