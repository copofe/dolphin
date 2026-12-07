class CapturePCM extends AudioWorkletProcessor {
 process(inputs) {
  const channel=inputs[0]?.[0]
  if(channel?.length){
   const pcm=new ArrayBuffer(channel.length*2),view=new DataView(pcm)
   for(let i=0;i<channel.length;i++){const value=Math.max(-1,Math.min(1,channel[i]));view.setInt16(i*2,Math.round(value*(value<0?32768:32767)),true)}
   this.port.postMessage(pcm,[pcm])
  }
  return true
 }
}
registerProcessor('gateway-pcm',CapturePCM)
