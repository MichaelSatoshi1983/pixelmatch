package main

import (
	"flag"
	"fmt"
	"image"
	"image/color"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	clrReset = ""
	clrDim   = ""
	clrRed   = ""
	clrGreen = ""
	clrYellow= ""
	clrBlue  = ""
	clrMag   = ""
	clrCyan  = ""
	clrBold  = ""
)

type cfgT struct {
	size int
	top int
	orient int
	ksize int
	hBins int
	sBins int
	vBins int
	pyr []int
	hogBins int
	msScales int
	workers int
	verbose bool
}
var cfg = cfgT{
	size: 256,
	top: 5,
	orient: 8,
	ksize: 21,
	hBins: 16,
	sBins: 4,
	vBins: 4,
	pyr: []int{1,2,4},
	hogBins: 8,
	msScales: 4,
	workers: 4,
	verbose: true,
}

func logInfo(f string, a ...any){ fmt.Printf(clrCyan+"[INFO] "+clrReset+f+"\n", a...) }
func logStep(f string, a ...any){ fmt.Printf(clrBlue+clrBold+"[STEP] "+clrReset+f+"\n", a...) }
func logWarn(f string, a ...any){ fmt.Printf(clrYellow+"[WARN] "+clrReset+f+"\n", a...) }
func logErr(f string, a ...any){ fmt.Printf(clrRed+"[ERR ] "+clrReset+f+"\n", a...) }
func logOk(f string, a ...any){ fmt.Printf(clrGreen+"[OK  ] "+clrReset+f+"\n", a...) }
func logDbg(f string, a ...any){ if cfg.verbose { fmt.Printf(clrDim+"[DBG ] "+clrReset+f+"\n", a...) } }

func openImage(path string) (image.Image, error) {
	f, err := os.Open(path)
	if err != nil { return nil, err }
	defer f.Close()
	img, _, err := image.Decode(f)
	return img, err
}
func isImageFile(name string) bool {
	l := strings.ToLower(name)
	return strings.HasSuffix(l, ".jpg")||strings.HasSuffix(l,".jpeg")||strings.HasSuffix(l,".png")||strings.HasSuffix(l,".gif")||strings.HasSuffix(l,".bmp")
}
func findImages(root string) ([]string, error) {
	var out []string
	err := filepath.Walk(root, func(path string, info os.FileInfo, err error) error{
		if err!=nil { return nil }
		if info.IsDir(){ return nil }
		if isImageFile(info.Name()) { out=append(out,path) }
		return nil
	})
	return out, err
}

func toRGBA(img image.Image) *image.RGBA {
	b := img.Bounds()
	dst := image.NewRGBA(image.Rect(0,0,b.Dx(),b.Dy()))
	for y:=b.Min.Y;y<b.Max.Y;y++{
		for x:=b.Min.X;x<b.Max.X;x++{
			dst.Set(x-b.Min.X,y-b.Min.Y,img.At(x,y))
		}
	}
	return dst
}
func resizeGrayFloat(img image.Image, w,h int) []float64 {
	src := toRGBA(img); sb:=src.Bounds(); sw,sh:=sb.Dx(),sb.Dy()
	out:=make([]float64,w*h)
	for y:=0;y<h;y++{
		sy:=int(float64(y)*float64(sh)/float64(h)+0.5); if sy>=sh{sy=sh-1}
		for x:=0;x<w;x++{
			sx:=int(float64(x)*float64(sw)/float64(w)+0.5); if sx>=sw{sx=sw-1}
			r,g,b,_:=src.At(sb.Min.X+sx,sb.Min.Y+sy).RGBA()
			r8:=float64(r>>8); g8:=float64(g>>8); b8:=float64(b>>8)
			out[y*w+x]=(0.299*r8+0.587*g8+0.114*b8)/255.0
		}
	}
	return out
}
func resizeRGB(img image.Image, w,h int) ([]uint8,[]uint8,[]uint8) {
	src := toRGBA(img); sb:=src.Bounds(); sw,sh:=sb.Dx(),sb.Dy()
	R:=make([]uint8,w*h); G:=make([]uint8,w*h); B:=make([]uint8,w*h)
	for y:=0;y<h;y++{
		sy:=int(float64(y)*float64(sh)/float64(h)+0.5); if sy>=sh{sy=sh-1}
		for x:=0;x<w;x++{
			sx:=int(float64(x)*float64(sw)/float64(w)+0.5); if sx>=sw{sx=sw-1}
			r,g,b,_:=src.At(sb.Min.X+sx,sb.Min.Y+sy).RGBA()
			i:=y*w+x
			R[i]=uint8(r>>8); G[i]=uint8(g>>8); B[i]=uint8(b>>8)
		}
	}
	return R,G,B
}

func rgbToHsv(r,g,b uint8)(float64,float64,float64){
	rf:=float64(r)/255; gf:=float64(g)/255; bf:=float64(b)/255
	max:=math.Max(rf,math.Max(gf,bf)); min:=math.Min(rf,math.Min(gf,bf))
	v:=max; d:=max-min; var s float64
	if max==0 { s=0 } else { s=d/max }
	var h float64
	if d==0 { h=0 } else {
		switch {
		case max==rf: h=(gf-bf)/d; if gf<bf{h+=6}
		case max==gf: h=(bf-rf)/d+2
		default: h=(rf-gf)/d+4
		}
		h/=6
	}
	return h*360, s, v
}
func hsvPyramidHist(img image.Image, hb,sb,vb int, levels []int) []float64 {
	b:=img.Bounds(); w,h:=b.Dx(),b.Dy()
	cellHistSize:=hb*sb*vb
	cells:=0; for _,l:=range levels{ cells+=l*l }
	out:=make([]float64, cellHistSize*cells)
	cellIdx:=0
	for _,l:=range levels{
		cw:=w/l; ch:=h/l
		for cy:=0; cy<l; cy++{
			for cx:=0; cx<l; cx++{
				sum:=0.0
				for y:=cy*ch; y<minInt((cy+1)*ch,h); y++{
					for x:=cx*cw; x<minInt((cx+1)*cw,w); x++{
						r,g,bb,_:=img.At(b.Min.X+x,b.Min.Y+y).RGBA()
						r8:=uint8(r>>8); g8:=uint8(g>>8); b8:=uint8(bb>>8)
						H,S,V:=rgbToHsv(r8,g8,b8)
						hi:=int(H*float64(hb)/360.0); if hi>=hb{hi=hb-1}
						si:=int(S*float64(sb)); if si>=sb{si=sb-1}
						vi:=int(V*float64(vb)); if vi>=vb{vi=vb-1}
						idx:=cellIdx*cellHistSize + hi*(sb*vb)+si*vb+vi
						out[idx]+=1; sum+=1
					}
				}
				if sum>0 {
					for i:=0;i<cellHistSize;i++{ out[cellIdx*cellHistSize+i]/=sum }
				}
				cellIdx++
			}
		}
	}
	return out
}
func bhattacharyya(a,b []float64) float64 {
	n:=minInt(len(a),len(b)); bc:=0.0
	for i:=0;i<n;i++{ bc+=math.Sqrt(a[i]*b[i]) }
	if bc<0{bc=0}; if bc>1{bc=1}
	return math.Sqrt(1-bc)
}

func sobelMagOri(gray []float64, w,h int)([]float64,[]float64){
	gxk:=[9]float64{-1,0,1,-2,0,2,-1,0,1}
	gyk:=[9]float64{-1,-2,-1,0,0,0,1,2,1}
	mag:=make([]float64,w*h); ori:=make([]float64,w*h)
	for y:=0;y<h;y++{
		for x:=0;x<w;x++{
			var gx,gy float64
			for ky:=-1;ky<=1;ky++{
				for kx:=-1;kx<=1;kx++{
					xx:=x+kx; yy:=y+ky
					if xx<0||xx>=w||yy<0||yy>=h{continue}
					v:=gray[yy*w+xx]
					gx+=v*gxk[(ky+1)*3+(kx+1)]
					gy+=v*gyk[(ky+1)*3+(kx+1)]
				}
			}
			i:=y*w+x
			mag[i]=math.Hypot(gx,gy)
			o:=math.Atan2(gy,gx); if o<0{o+=2*math.Pi}
			ori[i]=o
		}
	}
	return mag,ori
}
func hogPyramid(gray []float64, w,h,bins int, levels []int) []float64 {
	var desc []float64
	mag,ori:=sobelMagOri(gray,w,h)
	for _,l:=range levels{
		cw:=w/l; ch:=h/l
		for cy:=0; cy<l; cy++{
			for cx:=0; cx<l; cx++{
				hist:=make([]float64,bins)
				for y:=cy*ch; y<minInt((cy+1)*ch,h); y++{
					for x:=cx*cw; x<minInt((cx+1)*cw,w); x++{
						i:=y*w+x; o:=ori[i]; m:=mag[i]
						bi:=int(o/(2*math.Pi)*float64(bins)); if bi>=bins{bi=bins-1}
						hist[bi]+=m
					}
				}
				n:=0.0; for _,v:=range hist{n+=v*v}; if n>0{n=math.Sqrt(n)} else {n=1}
				for i:=0;i<bins;i++{ desc=append(desc, hist[i]/n) }
			}
		}
	}
	return desc
}

func makeGaborKernel(k int, sigma, theta, lambda, gamma, psi float64) [][]float64 {
	half:=k/2; kern:=make([][]float64,k); c:=math.Cos(theta); s:=math.Sin(theta)
	var sum float64
	for y:=-half;y<=half;y++{
		row:=make([]float64,k)
		for x:=-half;x<=half;x++{
			xp:=float64(x)*c+float64(y)*s
			yp:=-float64(x)*s+float64(y)*c
			exp:=math.Exp(-(xp*xp+(gamma*gamma)*(yp*yp))/(2*sigma*sigma))
			val:=exp*math.Cos(2*math.Pi*xp/lambda+psi)
			row[x+half]=val; sum+=val
		}
		kern[y+half]=row
	}
	mean:=sum/float64(k*k); var l1 float64
	for i:=0;i<k;i++{ for j:=0;j<k;j++{ kern[i][j]-=mean; l1+=math.Abs(kern[i][j]) } }
	if l1==0{l1=1}
	for i:=0;i<k;i++{ for j:=0;j<k;j++{ kern[i][j]/=l1 } }
	return kern
}
func convolveSame(input []float64, iw,ih int, kernel [][]float64, ksize int) []float64 {
	out:=make([]float64,iw*ih); half:=ksize/2
	for y:=0;y<ih;y++{
		for x:=0;x<iw;x++{
			var sum float64
			for ky:=0;ky<ksize;ky++{
				for kx:=0;kx<ksize;kx++{
					sx:=x+kx-half; sy:=y+ky-half
					if sx<0||sx>=iw||sy<0||sy>=ih{continue}
					sum+=input[sy*iw+sx]*kernel[ky][kx]
				}
			}
			out[y*iw+x]=sum
		}
	}
	return out
}
func boxSmooth(in []float64, w,h,ks int) []float64 {
	out:=make([]float64,w*h); half:=ks/2
	for y:=0;y<h;y++{
		for x:=0;x<w;x++{
			var s float64; c:=0
			for dy:=-half;dy<=half;dy++{
				for dx:=-half;dx<=half;dx++{
					xx:=x+dx; yy:=y+dy
					if xx<0||xx>=w||yy<0||yy>=h{continue}
					s+=in[yy*w+xx]; c++
				}
			}
			if c==0{out[y*w+x]=0}else{out[y*w+x]=s/float64(c)}
		}
	}
	return out
}
func gaborPyramid(gray []float64, w,h int, scales []float64, orientations, ksize int, levels []int) []float64 {
	var bank [][][]float64
	for _,s:=range scales{
		for o:=0;o<orientations;o++{
			theta:=float64(o)*math.Pi/float64(orientations)
			lambda:=s*4; kernel:=makeGaborKernel(ksize,s,theta,lambda,0.5,0)
			bank=append(bank,kernel)
		}
	}
	var desc []float64
	for _,k:=range bank{
		resp:=convolveSame(gray,w,h,k,ksize)
		for i:=0;i<len(resp);i++{ resp[i]=resp[i]*resp[i] }
		resp=boxSmooth(resp,w,h,3)
		desc=append(desc, spatialPyramid(resp,w,h,levels)...)
	}
	l2:=0.0; for _,v:=range desc{ l2+=v*v }; if l2==0{l2=1}
	l2=math.Sqrt(l2)
	for i:=range desc{ desc[i]/=l2 }
	return desc
}
func spatialPyramid(feat []float64, w,h int, levels []int) []float64 {
	var out []float64
	for _,l:=range levels{
		cw:=maxInt(1,w/l); ch:=maxInt(1,h/l)
		for cy:=0;cy<l;cy++{
			for cx:=0;cx<l;cx++{
				x0:=cx*cw; y0:=cy*ch; x1:=minInt((cx+1)*cw,w); y1:=minInt((cy+1)*ch,h)
				var s float64; c:=0
				for y:=y0;y<y1;y++{ for x:=x0;x<x1;x++{ s+=feat[y*w+x]; c++ } }
				if c==0{ out=append(out,0) } else { out=append(out,s/float64(c)) }
			}
		}
	}
	return out
}

func ssimGray(a,b []float64, w,h,block int)(float64,error){
	if len(a)!=len(b){ return 0, fmt.Errorf("len mismatch") }
	c1:=(0.01*255)*(0.01*255); c2:=(0.03*255)*(0.03*255)
	var sum float64; blocks:=0
	for by:=0; by<h; by+=block{
		for bx:=0; bx<w; bx+=block{
			bw:=minInt(block,w-bx); bh:=minInt(block,h-by)
			var muA,muB float64
			for y:=0;y<bh;y++{ for x:=0;x<bw;x++{ i:=(by+y)*w+(bx+x); muA+=a[i]*255; muB+=b[i]*255 } }
			n:=float64(bw*bh); if n==0{continue}
			muA/=n; muB/=n
			var vA,vB,cov float64
			for y:=0;y<bh;y++{
				for x:=0;x<bw;x++{
					i:=(by+y)*w+(bx+x)
					va:=a[i]*255-muA; vb:=b[i]*255-muB
					vA+=va*va; vB+=vb*vb; cov+=va*vb
				}
			}
			if n>1{ vA/=(n-1); vB/=(n-1); cov/=(n-1) }
			num:=(2*muA*muB+c1)*(2*cov+c2); den:=(muA*muA+muB*muB+c1)*(vA+vB+c2)
			var s float64; if den==0{ s=1 } else { s=num/den }
			if s<0{s=0}; if s>1{s=1}
			sum+=s; blocks++
		}
	}
	if blocks==0{ return 0, fmt.Errorf("no blocks") }
	return sum/float64(blocks), nil
}
func msSSIM(aImg,bImg image.Image, size,levels int) float64 {
	a:=resizeGrayFloat(aImg,size,size); b:=resizeGrayFloat(bImg,size,size)
	w:=size; h:=size; block:=8; ssum:=0.0; wsum:=0.0
	weights:=make([]float64,levels); for i:=0;i<levels;i++{ weights[i]=math.Pow(0.84, float64(i)) }
	for i:=0;i<levels;i++{
		s,_:=ssimGray(a,b,w,h,block); ssum+=s*weights[i]; wsum+=weights[i]
		a=down2(a,w,h); b=down2(b,w,h); w/=2; h/=2; if block>4{ block/=2 }
	}
	if wsum==0{wsum=1}
	return ssum/wsum
}
func down2(in []float64,w,h int) []float64 {
	nw:=maxInt(1,w/2); nh:=maxInt(1,h/2); out:=make([]float64,nw*nh)
	for y:=0;y<nh;y++{
		for x:=0;x<nw;x++{
			x0:=x*2; y0:=y*2; var s float64; c:=0
			for yy:=0;yy<2;yy++{ for xx:=0;xx<2;xx++{
				xx2:=x0+xx; yy2:=y0+yy; if xx2<w && yy2<h { s+=in[yy2*w+xx2]; c++ }
			}}
			if c==0{ out[y*nw+x]=0 } else { out[y*nw+x]=s/float64(c) }
		}
	}
	return out
}

func dct2D(a []float64, n int) []float64 {
	out:=make([]float64,n*n); c:=func(u int) float64 { if u==0 { return 1/math.Sqrt2 } ; return 1 }
	for u:=0;u<n;u++{
		for v:=0;v<n;v++{
			sum:=0.0
			for x:=0;x<n;x++{
				for y:=0;y<n;y++{
					sum+=a[y*n+x]*math.Cos((float64(2*x)+1)*float64(u)*math.Pi/(2*float64(n)))*math.Cos((float64(2*y)+1)*float64(v)*math.Pi/(2*float64(n)))
				}
			}
			out[v*n+u]=0.25*c(u)*c(v)*sum
		}
	}
	return out
}
func pHash64(img image.Image) uint64 {
	N:=32; g:=resizeGrayFloat(img,N,N)
	d:=dct2D(g,N); m:=0.0; cnt:=0
	for y:=0;y<8;y++{ for x:=0;x<8;x++{
		if x==0&&y==0{ continue }
		m+=d[y*N+x]; cnt++
	}}
	if cnt==0{cnt=1}; m/=float64(cnt)
	var h uint64; bit:=0
	for y:=0;y<8;y++{
		for x:=0;x<8;x++{
			if x==0&&y==0{ continue }
			if d[y*N+x]>m { h|=(1<<bit) }
			bit++; if bit>=64 { break }
		}
		if bit>=64{break}
	}
	return h
}
func ham64(a,b uint64) float64 {
	x:=a^b; c:=0
	for x!=0 { x&=x-1; c++ }
	return float64(c)/64.0
}

func cosine(a,b []float64) float64 {
	n:=minInt(len(a),len(b)); var da,db,dot float64
	for i:=0;i<n;i++{ av:=a[i]; bv:=b[i]; dot+=av*bv; da+=av*av; db+=bv*bv }
	if da==0||db==0{ return 0 }
	return dot/(math.Sqrt(da)*math.Sqrt(db))
}

type features struct{
	path string
	w int
	h int
	gray []float64
	hsvHist []float64
	hog []float64
	gabor []float64
	pHash uint64
}
type result struct{
	path string
	dColor float64
	dHog float64
	dGabor float64
	dHash float64
	dSSIM float64
	score float64
	cosHog float64
	cosGabor float64
	ssim float64
}

func buildFeatures(img image.Image) features {
	g:=resizeGrayFloat(img,cfg.size,cfg.size)
	R,G,B:=resizeRGB(img,cfg.size,cfg.size)
	rr:=image.NewRGBA(image.Rect(0,0,cfg.size,cfg.size))
	for y:=0;y<cfg.size;y++{ for x:=0;x<cfg.size;x++{ i:=y*cfg.size+x; rr.Set(x,y,color.RGBA{R[i],G[i],B[i],255}) } }
	hsv:=hsvPyramidHist(rr,cfg.hBins,cfg.sBins,cfg.vBins,cfg.pyr)
	hog:=hogPyramid(g,cfg.size,cfg.size,cfg.hogBins,cfg.pyr)
	scales:=[]float64{2,4,8,16}
	gabor:=gaborPyramid(g,cfg.size,cfg.size,scales,cfg.orient,cfg.ksize,cfg.pyr)
	ph:=pHash64(rr)
	return features{w:cfg.size,h:cfg.size,gray:g,hsvHist:hsv,hog:hog,gabor:gabor,pHash:ph}
}

func minInt(a,b int) int { if a<b{return a};return b }
func maxInt(a,b int) int { if a>b{return a};return b }

func normalizeMinMax(vals []float64) []float64 {
	if len(vals)==0{return vals}
	mn:=vals[0]; mx:=vals[0]
	for _,v:=range vals{ if v<mn{mn=v}; if v>mx{mx=v} }
	out:=make([]float64,len(vals))
	if mx==mn { for i:=range out{ out[i]=0.5 } ; return out }
	for i,v:=range vals{ out[i]=(v-mn)/(mx-mn) }
	return out
}
func ranks(vals []float64, asc bool) []float64 {
	idx:=make([]int,len(vals)); for i:=range idx{idx[i]=i}
	sort.Slice(idx, func(i,j int)bool{
		if asc { return vals[idx[i]]<vals[idx[j]] } else { return vals[idx[i]]>vals[idx[j]] }
	})
	r:=make([]float64,len(vals))
	for k,i:=range idx{ r[i]=float64(k+1) }
	return r
}

func main(){
	var target,dir string
	flag.StringVar(&target,"target","", "目标图片路径")
	flag.StringVar(&dir,"dir",".","检索目录")
	flag.IntVar(&cfg.top,"top",cfg.top,"TopN")
	flag.IntVar(&cfg.size,"size",cfg.size,"重采样尺寸")
	flag.IntVar(&cfg.orient,"orient",cfg.orient,"Gabor方向数")
	flag.IntVar(&cfg.ksize,"ksize",cfg.ksize,"Gabor核大小")
	flag.IntVar(&cfg.hBins,"hbins",cfg.hBins,"H bins")
	flag.IntVar(&cfg.sBins,"sbins",cfg.sBins,"S bins")
	flag.IntVar(&cfg.vBins,"vbins",cfg.vBins,"V bins")
	flag.IntVar(&cfg.hogBins,"hogbins",cfg.hogBins,"HOG bins")
	flag.IntVar(&cfg.workers,"workers",cfg.workers,"并发度")
	flag.BoolVar(&cfg.verbose,"v",cfg.verbose,"日志详尽")
	flag.Parse()

	if target=="" { logErr("缺少 -target"); os.Exit(2) }
	start:=time.Now()
	logStep("准备加载目标图片")
	timg,err:=openImage(target); if err!=nil{ logErr("目标图片失败: %v",err); os.Exit(1)}
	logInfo("计算目标特征")
	tf:=buildFeatures(timg)

	logStep("扫描目录: %s", dir)
	all,err:=findImages(dir); if err!=nil{ logErr("遍历失败: %v",err); os.Exit(1)}
	absT,_:=filepath.Abs(target)
	var list []string
	for _,p:=range all{ ap,_:=filepath.Abs(p); if ap==absT{continue}; list=append(list,p) }
	if len(list)==0 { logWarn("目录无其他图片"); os.Exit(0) }
	logInfo("候选图片数: %d", len(list))

	type item struct{ p string; r result; ok bool }
	in:=make(chan string, cfg.workers*2)
	out:=make(chan item, len(list))
	wg:=sync.WaitGroup{}
	sem:=make(chan struct{}, cfg.workers)
	for i:=0;i<cfg.workers;i++{
		wg.Add(1)
		go func(){
			defer wg.Done()
			for p:= range in {
				sem<-struct{}{}
				img, e := openImage(p)
				if e!=nil { <-sem; out<-item{p:p,ok:false}; continue }
				ff:=buildFeatures(img)
				cColor:=bhattacharyya(tf.hsvHist, ff.hsvHist)
				cHog:=1.0 - cosine(tf.hog, ff.hog)
				cGabor:=1.0 - cosine(tf.gabor, ff.gabor)
				s:=msSSIM(timg, img, 128, 4)
				h:=ham64(tf.pHash, ff.pHash)
				res:=result{
					path:p,
					dColor:cColor,
					dHog:cHog,
					dGabor:cGabor,
					dHash:h,
					dSSIM:1.0 - s,
					cosHog:1.0-cHog,
					cosGabor:1.0-cGabor,
					ssim:s,
				}
				<-sem
				out<-item{p:p, r:res, ok:true}
			}
		}()
	}
	go func(){ for _,p:=range list{ in<-p }; close(in) }()
	go func(){ wg.Wait(); close(out) }()

	var results []result
	done:=0
	for it:= range out {
		done++
		if it.ok {
			results=append(results, it.r)
			if cfg.verbose {
				fmt.Printf("%s[SCAN]%s %s  c=%.4f hog=%.4f gabor=%.4f ssim=%.4f ph=%.4f\n",
					clrMag, clrReset, it.p, it.r.dColor, it.r.dHog, it.r.dGabor, it.r.ssim, it.r.dHash)
			}
		} else {
			logWarn("跳过: %s", it.p)
		}
		if done%25==0 { logDbg("已处理 %d/%d", done, len(list)) }
	}

	if len(results)==0 { logWarn("没有可比较图片"); os.Exit(0) }

	colorArr:=make([]float64,len(results))
	hogArr:=make([]float64,len(results))
	gaborArr:=make([]float64,len(results))
	hashArr:=make([]float64,len(results))
	ssimArr:=make([]float64,len(results))
	for i,r:=range results{
		colorArr[i]=r.dColor
		hogArr[i]=r.dHog
		gaborArr[i]=r.dGabor
		hashArr[i]=r.dHash
		ssimArr[i]=r.dSSIM
	}
	nColor:=normalizeMinMax(colorArr)
	nHog:=normalizeMinMax(hogArr)
	nGabor:=normalizeMinMax(gaborArr)
	nHash:=normalizeMinMax(hashArr)
	nSSIM:=normalizeMinMax(ssimArr)

	rColor:=ranks(colorArr,true)
	rHog:=ranks(hogArr,true)
	rGabor:=ranks(gaborArr,true)
	rHash:=ranks(hashArr,true)
	rSSIM:=ranks(ssimArr,true)

	wColor:=0.30; wHog:=0.20; wGabor:=0.30; wHash:=0.10; wSSIM:=0.40
	wSum:=wColor+wHog+wGabor+wHash+wSSIM
	for i:=range results{
		s1:= (wColor*nColor[i]+wHog*nHog[i]+wGabor*nGabor[i]+wHash*nHash[i]+wSSIM*nSSIM[i])/wSum
		s2:= (rColor[i]+rHog[i]+rGabor[i]+rHash[i]+rSSIM[i]) / 5.0
		results[i].score = 0.6*s1 + 0.4*(s2/float64(len(results)))
	}

	sort.Slice(results, func(i,j int)bool{ return results[i].score < results[j].score })

	if cfg.top<=0 || cfg.top>len(results){ cfg.top=len(results) }
	elapsed:=time.Since(start)
	logOk("完成。总耗时: %s", elapsed)
	fmt.Println()
	fmt.Printf(clrBold+"Top %d 相似结果（分数越低越相似）"+clrReset+"\n\n", cfg.top)
	for i:=0;i<cfg.top;i++{
		r:=results[i]
		colorPick:=clrReset
		if i==0 { colorPick=clrGreen }
		fmt.Printf("%s%2d) %s%s\n", colorPick, i+1, r.path, clrReset)
		fmt.Printf("    %sfinal=%.6f%s  %scolor=%.4f%s  %shog(cos)=%.4f%s  %sgabor(cos)=%.4f%s  %ssssim=%.4f%s  %sphash=%.4f%s\n",
			clrBold, r.score, clrReset,
			clrBlue, r.dColor, clrReset,
			clrMag, r.cosHog, clrReset,
			clrCyan, r.cosGabor, clrReset,
			clrGreen, r.ssim, clrReset,
			clrYellow, r.dHash, clrReset,
		)
	}

	fmt.Println()
	logStep("诊断摘要")
	best:=results[0]
	logInfo("Best: %s", best.path)
	logInfo("组件: color=%.4f hog=%.4f gabor=%.4f ssim=%.4f phash=%.4f", best.dColor, best.dHog, best.dGabor, best.ssim, best.dHash)
}

